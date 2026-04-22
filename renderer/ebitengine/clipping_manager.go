package renderer

import (
	"math"

	"github.com/shaolei/cubism-go/internal/cubismmodel"
	"github.com/shaolei/cubism-go/internal/cubismusermodel"
	cubismmath "github.com/shaolei/cubism-go/internal/math"
)

const (
	// 默认遮罩纹理尺寸
	DefaultMaskBufferSize = 256

	// 颜色通道数量 (RGBA)
	ColorChannelCount = 4

	// 单纹理最大遮罩数 (默认)
	ClippingMaskMaxCountOnDefault = 36
	// 多纹理时每纹理最大遮罩数
	ClippingMaskMaxCountOnMultiRenderTexture = 32
)

// ClippingManager 管理所有遮罩组的生命周期和纹理布局
type ClippingManager struct {
	// 遮罩上下文列表
	clippingContextListForMask      []*ClippingContext // 所有唯一遮罩组
	clippingContextListForDraw      []*ClippingContext // 每个 Drawable 对应的遮罩上下文 (索引对齐)
	clippingContextListForOffscreen []*ClippingContext // 每个 Offscreen 对应的遮罩上下文

	// 通道标志色 (用于着色器通道选择)
	channelColors []*cubismmodel.CubismTextureColor

	// 临时变量 (避免重复分配)
	tmpBoundsOnModel *cubismmath.RectF
	tmpMatrix        *cubismmath.Matrix44
	tmpMatrixForMask *cubismmath.Matrix44
	tmpMatrixForDraw *cubismmath.Matrix44

	// 配置
	renderTextureCount int    // 使用的遮罩纹理数量
	maskBufferSize     int    // 遮罩纹理尺寸 (正方形)
	clearedMaskFlags   []bool // 每张纹理的清除标记
}

// NewClippingManager 创建一个新的遮罩管理器
func NewClippingManager() *ClippingManager {
	cm := &ClippingManager{
		clippingContextListForMask:      make([]*ClippingContext, 0),
		clippingContextListForDraw:      make([]*ClippingContext, 0),
		clippingContextListForOffscreen: make([]*ClippingContext, 0),
		channelColors: []*cubismmodel.CubismTextureColor{
			{R: 1.0, G: 0.0, B: 0.0, A: 0.0},
			{R: 0.0, G: 1.0, B: 0.0, A: 0.0},
			{R: 0.0, G: 0.0, B: 1.0, A: 0.0},
			{R: 0.0, G: 0.0, B: 0.0, A: 1.0},
		},
		tmpBoundsOnModel:   cubismmath.NewRectF(0, 0, 0, 0),
		tmpMatrix:          cubismmath.NewMatrix44(),
		tmpMatrixForMask:   cubismmath.NewMatrix44(),
		tmpMatrixForDraw:   cubismmath.NewMatrix44(),
		renderTextureCount: 1,
		maskBufferSize:     DefaultMaskBufferSize,
		clearedMaskFlags:   make([]bool, 1),
	}
	return cm
}

// Initialize 分析模型遮罩关系，构建上下文列表
func (cm *ClippingManager) Initialize(model *cubismusermodel.CubismUserModel, maskBufferCount int, objectType int) {
	cm.renderTextureCount = maskBufferCount
	if cm.renderTextureCount < 1 {
		cm.renderTextureCount = 1
	}

	// 根据 objectType 确定处理 Drawable 还是 Offscreen
	var objectCount int
	var objectMaskCounts []int32
	var objectMasks [][]int32
	var contextList *[]*ClippingContext

	switch objectType {
	case ObjectTypeDrawable:
		objectCount = len(model.GetModel().Drawables())
		contextList = &cm.clippingContextListForDraw
		// 从 Drawable 中提取遮罩数据
		drawables := model.GetModel().Drawables()
		objectMaskCounts = make([]int32, objectCount)
		objectMasks = make([][]int32, objectCount)
		for i := 0; i < objectCount; i++ {
			objectMaskCounts[i] = int32(len(drawables[i].Masks))
			objectMasks[i] = drawables[i].Masks
		}
	case ObjectTypeOffscreen:
		objectCount = len(model.GetModel().Offscreens())
		contextList = &cm.clippingContextListForOffscreen
		offscreens := model.GetModel().Offscreens()
		objectMaskCounts = make([]int32, objectCount)
		objectMasks = make([][]int32, objectCount)
		for i := 0; i < objectCount; i++ {
			objectMaskCounts[i] = int32(len(offscreens[i].Masks))
			objectMasks[i] = offscreens[i].Masks
		}
	default:
		return
	}

	// 预分配 contextList 大小
	*contextList = make([]*ClippingContext, objectCount)

	for i := 0; i < objectCount; i++ {
		if objectMaskCounts[i] <= 0 {
			(*contextList)[i] = nil
			continue
		}

		// 查找是否已存在相同的遮罩组合
		existingCtx := cm.findSameClip(objectMasks[i])
		if existingCtx == nil {
			// 创建新的遮罩上下文
			existingCtx = NewClippingContext(cm, objectMasks[i])
			cm.clippingContextListForMask = append(cm.clippingContextListForMask, existingCtx)
		}

		// 将当前对象添加到被裁剪列表
		if objectType == ObjectTypeDrawable {
			existingCtx.AddClippedDrawable(int32(i))
		} else {
			existingCtx.AddClippedOffscreen(int32(i))
		}

		(*contextList)[i] = existingCtx
	}
}

// findSameClip 查找是否已存在完全相同的遮罩组合
func (cm *ClippingManager) findSameClip(masks []int32) *ClippingContext {
	for _, ctx := range cm.clippingContextListForMask {
		if ctx.ClippingIdCount != len(masks) {
			continue
		}
		// 检查每个元素是否匹配（忽略顺序，因为官方实现也不要求顺序完全一致）
		matchCount := 0
		for _, id1 := range ctx.ClippingIdList {
			for _, id2 := range masks {
				if id1 == id2 {
					matchCount++
					break
				}
			}
		}
		if matchCount == ctx.ClippingIdCount {
			return ctx
		}
	}
	return nil
}

// CalcClippedTotalBounds 计算被指定遮罩组裁剪的所有对象的模型空间包围盒
func (cm *ClippingManager) CalcClippedTotalBounds(model *cubismmodel.CubismModel, ctx *ClippingContext, objectType int) {
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := -float32(math.MaxFloat32), -float32(math.MaxFloat32)

	var clippedList []int32
	if objectType == ObjectTypeDrawable {
		clippedList = ctx.ClippedDrawableList
	} else {
		clippedList = ctx.ClippedOffscreenList
	}

	if len(clippedList) == 0 {
		ctx.IsUsing = false
		ctx.AllClippedDrawRect.SetRect(cubismmath.NewRectF(0, 0, 0, 0))
		return
	}

	drawables := model.Drawables()
	for _, idx := range clippedList {
		verts := drawables[idx].VertexPositions
		if len(verts) == 0 {
			continue
		}
		for _, v := range verts {
			if v.X < minX {
				minX = v.X
			}
			if v.X > maxX {
				maxX = v.X
			}
			if v.Y < minY {
				minY = v.Y
			}
			if v.Y > maxY {
				maxY = v.Y
			}
		}
	}

	if minX == float32(math.MaxFloat32) {
		ctx.IsUsing = false
		ctx.AllClippedDrawRect.SetRect(cubismmath.NewRectF(0, 0, 0, 0))
	} else {
		ctx.IsUsing = true
		ctx.AllClippedDrawRect.X = minX
		ctx.AllClippedDrawRect.Y = minY
		ctx.AllClippedDrawRect.Width = maxX - minX
		ctx.AllClippedDrawRect.Height = maxY - minY
	}
}

// SetupLayoutBounds 计算所有遮罩在纹理上的布局 (核心打包算法)
func (cm *ClippingManager) SetupLayoutBounds(usingClipCount int) {
	if usingClipCount <= 0 {
		return
	}

	maxCount := ClippingMaskMaxCountOnDefault
	if cm.renderTextureCount > 1 {
		maxCount = ClippingMaskMaxCountOnMultiRenderTexture * cm.renderTextureCount
	}
	if usingClipCount > maxCount {
		// 超出限制，强制所有遮罩占用全通道，覆盖绘制
		for _, ctx := range cm.clippingContextListForMask {
			ctx.LayoutChannelIndex = 0
			ctx.LayoutBounds.X = 0
			ctx.LayoutBounds.Y = 0
			ctx.LayoutBounds.Width = 1.0
			ctx.LayoutBounds.Height = 1.0
			ctx.BufferIndex = 0
		}
		return
	}

	// 每纹理分配数量 (向上取整)
	countPerSheet := (usingClipCount + cm.renderTextureCount - 1) / cm.renderTextureCount
	divCount := countPerSheet / ColorChannelCount
	modCount := countPerSheet % ColorChannelCount

	curClipIndex := 0
	for rtIdx := 0; rtIdx < cm.renderTextureCount; rtIdx++ {
		for chIdx := 0; chIdx < ColorChannelCount; chIdx++ {
			// 计算当前通道应分配的遮罩数量
			layoutCount := divCount
			if chIdx < modCount {
				layoutCount++
			}
			if layoutCount == 0 {
				continue
			}

			// 根据数量分配子区域
			switch {
			case layoutCount == 1:
				ctx := cm.clippingContextListForMask[curClipIndex]
				ctx.LayoutChannelIndex = chIdx
				ctx.LayoutBounds.X = 0
				ctx.LayoutBounds.Y = 0
				ctx.LayoutBounds.Width = 1.0
				ctx.LayoutBounds.Height = 1.0
				ctx.BufferIndex = rtIdx
				curClipIndex++

			case layoutCount == 2:
				for i := 0; i < 2; i++ {
					ctx := cm.clippingContextListForMask[curClipIndex]
					ctx.LayoutChannelIndex = chIdx
					ctx.LayoutBounds.X = float32(i) * 0.5
					ctx.LayoutBounds.Y = 0
					ctx.LayoutBounds.Width = 0.5
					ctx.LayoutBounds.Height = 1.0
					ctx.BufferIndex = rtIdx
					curClipIndex++
				}

			case layoutCount <= 4:
				for i := 0; i < layoutCount; i++ {
					ctx := cm.clippingContextListForMask[curClipIndex]
					ctx.LayoutChannelIndex = chIdx
					ctx.LayoutBounds.X = float32(i%2) * 0.5
					ctx.LayoutBounds.Y = float32(i/2) * 0.5
					ctx.LayoutBounds.Width = 0.5
					ctx.LayoutBounds.Height = 0.5
					ctx.BufferIndex = rtIdx
					curClipIndex++
				}

			default: // layoutCount <= 9
				for i := 0; i < layoutCount; i++ {
					ctx := cm.clippingContextListForMask[curClipIndex]
					ctx.LayoutChannelIndex = chIdx
					ctx.LayoutBounds.X = float32(i%3) / 3.0
					ctx.LayoutBounds.Y = float32(i/3) / 3.0
					ctx.LayoutBounds.Width = 1.0 / 3.0
					ctx.LayoutBounds.Height = 1.0 / 3.0
					ctx.BufferIndex = rtIdx
					curClipIndex++
				}
			}
		}
	}
}

// CreateMatrixForMask 计算遮罩矩阵
func (cm *ClippingManager) CreateMatrixForMask(isRightHanded bool, layoutBounds *cubismmath.RectF, scaleX, scaleY float32) {
	cm.tmpMatrix.LoadIdentity()
	// 将布局 UV [0,1] 转换到 NDC [-1,1]
	cm.tmpMatrix.TranslateRelative(-1.0, -1.0)
	cm.tmpMatrix.ScaleRelative(2.0, 2.0)

	// 应用布局区域和缩放
	cm.tmpMatrix.TranslateRelative(layoutBounds.X, layoutBounds.Y)
	cm.tmpMatrix.ScaleRelative(scaleX, scaleY)
	cm.tmpMatrix.TranslateRelative(-cm.tmpBoundsOnModel.X, -cm.tmpBoundsOnModel.Y)

	cm.tmpMatrixForMask.SetMatrix(cm.tmpMatrix.GetArray())

	// 用于绘制的矩阵 (考虑右手系)
	cm.tmpMatrix.LoadIdentity()
	ySign := float32(1.0)
	if isRightHanded {
		ySign = -1.0
	}
	cm.tmpMatrix.TranslateRelative(layoutBounds.X, layoutBounds.Y*ySign)
	cm.tmpMatrix.ScaleRelative(scaleX, scaleY*ySign)
	cm.tmpMatrix.TranslateRelative(-cm.tmpBoundsOnModel.X, -cm.tmpBoundsOnModel.Y)

	cm.tmpMatrixForDraw.SetMatrix(cm.tmpMatrix.GetArray())
}

// SetupMatrixForHighPrecision 高精度模式下的矩阵计算 (每个遮罩单独计算)
func (cm *ClippingManager) SetupMatrixForHighPrecision(model *cubismmodel.CubismModel, isRightHanded bool, objectType int, mvp *cubismmath.Matrix44) {
	usingClipCount := 0
	for _, ctx := range cm.clippingContextListForMask {
		cm.CalcClippedTotalBounds(model, ctx, objectType)
		if ctx.IsUsing {
			usingClipCount++
		}
	}
	if usingClipCount == 0 {
		return
	}

	cm.SetupLayoutBounds(usingClipCount)

	// 重置清除标记
	if len(cm.clearedMaskFlags) != cm.renderTextureCount {
		cm.clearedMaskFlags = make([]bool, cm.renderTextureCount)
	}
	for i := range cm.clearedMaskFlags {
		cm.clearedMaskFlags[i] = false
	}

	ppu := float32(1.0) // 官方从模型获取 PixelsPerUnit，此处可扩展
	maskPixelSize := float32(cm.maskBufferSize)

	for _, ctx := range cm.clippingContextListForMask {
		if !ctx.IsUsing {
			continue
		}

		rect := ctx.AllClippedDrawRect
		layout := ctx.LayoutBounds
		margin := float32(0.05)

		physicalWidth := layout.Width * maskPixelSize
		physicalHeight := layout.Height * maskPixelSize

		cm.tmpBoundsOnModel.SetRect(rect)
		scaleX, scaleY := float32(0.0), float32(0.0)

		if cm.tmpBoundsOnModel.Width*ppu > physicalWidth {
			cm.tmpBoundsOnModel.Expand(rect.Width*margin, 0)
			scaleX = layout.Width / cm.tmpBoundsOnModel.Width
		} else {
			scaleX = ppu / physicalWidth
		}

		if cm.tmpBoundsOnModel.Height*ppu > physicalHeight {
			cm.tmpBoundsOnModel.Expand(0, rect.Height*margin)
			scaleY = layout.Height / cm.tmpBoundsOnModel.Height
		} else {
			scaleY = ppu / physicalHeight
		}

		cm.CreateMatrixForMask(isRightHanded, layout, scaleX, scaleY)
		ctx.MatrixForMask.SetMatrix(cm.tmpMatrixForMask.GetArray())
		ctx.MatrixForDraw.SetMatrix(cm.tmpMatrixForDraw.GetArray())

		if objectType == ObjectTypeOffscreen && mvp != nil {
			invMvp := mvp.GetInvert()
			ctx.MatrixForDraw.MultiplyByMatrix(invMvp)
		}
	}
}

// 常量定义对象类型
const (
	ObjectTypeDrawable  = 0
	ObjectTypeOffscreen = 2
)

// 以下是获取方法
func (cm *ClippingManager) GetClippingContextListForDraw() []*ClippingContext {
	return cm.clippingContextListForDraw
}

func (cm *ClippingManager) GetClippingContextListForOffscreen() []*ClippingContext {
	return cm.clippingContextListForOffscreen
}

func (cm *ClippingManager) GetClippingContextListForMask() []*ClippingContext {
	return cm.clippingContextListForMask
}

func (cm *ClippingManager) GetChannelFlagAsColor(channelIndex int) *cubismmodel.CubismTextureColor {
	if channelIndex >= 0 && channelIndex < len(cm.channelColors) {
		return cm.channelColors[channelIndex]
	}
	return cm.channelColors[0]
}

func (cm *ClippingManager) GetRenderTextureCount() int {
	return cm.renderTextureCount
}

func (cm *ClippingManager) GetMaskBufferSize() int {
	return cm.maskBufferSize
}

func (cm *ClippingManager) SetMaskBufferSize(size int) {
	cm.maskBufferSize = size
}

func (cm *ClippingManager) GetClearedMaskFlags() []bool {
	return cm.clearedMaskFlags
}
