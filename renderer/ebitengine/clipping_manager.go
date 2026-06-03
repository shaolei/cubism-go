package renderer

import (
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/shaolei/cubism-go"
	"github.com/shaolei/cubism-go/internal/core/drawable"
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

// ClippingBackend abstracts mask atlas management from the renderer.
type ClippingBackend interface {
	GetClipContext(drawableIndex int) *ClippingContext
	GetClipContextForOffscreen(offscreenIndex int) *ClippingContext
}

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
	renderTextureCount int // 使用的遮罩纹理数量
	maskBufferSize     int // 遮罩纹理尺寸 (正方形)

	// Ebiten cannot cheaply emulate OpenGL's RGBA channel-packed mask atlas.
	// Store one alpha mask texture per clipping context instead.
	maskImages map[*ClippingContext]*ebiten.Image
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
		maskImages:         make(map[*ClippingContext]*ebiten.Image),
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
// 同时包含遮罩形状 drawable 的顶点，确保遮罩纹理覆盖遮罩形状和被裁剪对象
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

	// 包含被裁剪对象的顶点。Drawable 直接取自身顶点；Offscreen
	// 需要取 owner part 子树下所有 drawable，否则会把 offscreen index
	// 错当 drawable index，导致 Cubism 5.3 的 pupil/transparent 分组 mask 矩阵错误。
	for _, idx := range clippedList {
		if objectType == ObjectTypeDrawable {
			if int(idx) >= len(drawables) {
				continue
			}
			minX, minY, maxX, maxY = includeDrawableBounds(drawables[idx].VertexPositions, minX, minY, maxX, maxY)
			continue
		}

		offscreens := model.Offscreens()
		if int(idx) >= len(offscreens) {
			continue
		}
		ownerPartIndex := offscreens[idx].OwnerPartIndex
		for drawableIndex := range drawables {
			parentPartIndex := model.Core().GetDrawableParentPartIndex(model.ModelPtr(), int32(drawableIndex))
			if !isPartInSubtree(model, parentPartIndex, ownerPartIndex) {
				continue
			}
			minX, minY, maxX, maxY = includeDrawableBounds(drawables[drawableIndex].VertexPositions, minX, minY, maxX, maxY)
		}
	}

	// 同时包含遮罩形状 drawable 的顶点，确保遮罩纹理覆盖遮罩形状
	for _, maskIdx := range ctx.ClippingIdList {
		if int(maskIdx) >= len(drawables) {
			continue
		}
		minX, minY, maxX, maxY = includeDrawableBounds(drawables[maskIdx].VertexPositions, minX, minY, maxX, maxY)
	}

	if minX == float32(math.MaxFloat32) {
		ctx.IsUsing = false
		ctx.AllClippedDrawRect.SetRect(cubismmath.NewRectF(0, 0, 0, 0))
	} else {
		ctx.IsUsing = true
		// Expand by 40% to cover clipped drawables near mask edges
		const margin = 0.1
		dx := (maxX - minX) * margin
		dy := (maxY - minY) * margin
		ctx.AllClippedDrawRect.X = minX - dx
		ctx.AllClippedDrawRect.Y = minY - dy
		ctx.AllClippedDrawRect.Width = (maxX - minX) + 2*dx
		ctx.AllClippedDrawRect.Height = (maxY - minY) + 2*dy
	}
}

func includeDrawableBounds(verts []drawable.Vector2, minX, minY, maxX, maxY float32) (float32, float32, float32, float32) {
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
	return minX, minY, maxX, maxY
}

func isPartInSubtree(model *cubismmodel.CubismModel, partIndex, ownerPartIndex int32) bool {
	for partIndex != -1 {
		if partIndex == ownerPartIndex {
			return true
		}
		partIndex = model.Core().GetPartParentPartIndex(model.ModelPtr(), partIndex)
	}
	return false
}

// SetupLayoutBounds 计算所有遮罩在纹理上的布局 (核心打包算法)
func (cm *ClippingManager) SetupLayoutBounds(usingClipCount int) {
	if usingClipCount <= 0 {
		return
	}

	// Each clipping context owns an independent mask image, so every context can
	// use the full texture. The original SDK packs contexts into RGBA channels
	// in one render target, which is not a good fit for Ebiten's draw model.
	for _, ctx := range cm.clippingContextListForMask {
		if !ctx.IsUsing {
			continue
		}
		ctx.LayoutChannelIndex = 0
		ctx.LayoutBounds.X = 0
		ctx.LayoutBounds.Y = 0
		ctx.LayoutBounds.Width = 1.0
		ctx.LayoutBounds.Height = 1.0
		ctx.BufferIndex = 0
	}
	return
}

func (cm *ClippingManager) setupPackedLayoutBounds(usingClipCount int) {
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
// 直接手动构建矩阵，避免 Go 左乘与 C++ 右乘的顺序差异
func (cm *ClippingManager) CreateMatrixForMask(isRightHanded bool, layoutBounds *cubismmath.RectF, scaleX, scaleY float32) {
	boundsX := cm.tmpBoundsOnModel.X
	boundsY := cm.tmpBoundsOnModel.Y

	// MatrixForMask: 模型坐标 → NDC [-1,1]（用于遮罩形状渲染到遮罩纹理）
	// 公式：ndc = (layout + scale * (model - bounds)) * 2 - 1
	//      ndc.x = (layout.X + scaleX * (model.X - bounds.X)) * 2 - 1
	//      ndc.y = (layout.Y + scaleY * (model.Y - bounds.Y)) * 2 - 1
	sx := scaleX * 2.0
	sy := scaleY * 2.0
	tx := (layoutBounds.X-scaleX*boundsX)*2.0 - 1.0
	ty := (layoutBounds.Y-scaleY*boundsY)*2.0 - 1.0
	cm.tmpMatrixForMask.Tr = [16]float32{
		sx, 0, 0, 0,
		0, sy, 0, 0,
		0, 0, 1, 0,
		tx, ty, 0, 1,
	}

	// MatrixForDraw: 模型坐标 → UV [0,1]（用于遮罩采样）
	// 公式：uv = layout + scale * (model - bounds)
	//      uv.x = layout.X + scaleX * (model.X - bounds.X)
	//      uv.y = layout.Y + scaleY * (model.Y - bounds.Y)
	// 注意：MatrixForDraw 输出 UV 坐标（不是 NDC），采样时需要额外转换
	sx2 := scaleX
	sy2 := scaleY
	tx2 := layoutBounds.X - scaleX*boundsX
	ty2 := layoutBounds.Y - scaleY*boundsY
	if isRightHanded {
		sy2 = -sy2
		ty2 = -ty2
	}
	cm.tmpMatrixForDraw.Tr = [16]float32{
		sx2, 0, 0, 0,
		0, sy2, 0, 0,
		0, 0, 1, 0,
		tx2, ty2, 0, 1,
	}
}

// MarkAllDirty marks all clipping contexts as needing matrix recalculation.
func (cm *ClippingManager) MarkAllDirty() {
	for _, ctx := range cm.clippingContextListForMask {
		ctx.Dirty = true
	}
}

// SetupMatrixForHighPrecision 高精度模式下的矩阵计算 (每个遮罩单独计算)
func (cm *ClippingManager) SetupMatrixForHighPrecision(model *cubismmodel.CubismModel, rendererDrawables []cubism.Drawable, isRightHanded bool, objectType int, mvp *cubismmath.Matrix44, ppu float32) {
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

	maskPixelSize := float32(cm.maskBufferSize)

	for _, ctx := range cm.clippingContextListForMask {
		if !ctx.IsUsing || !ctx.Dirty {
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
		ctx.Dirty = false

		if objectType == ObjectTypeOffscreen && mvp != nil {
			invMvp := mvp.GetInvert()
			ctx.MatrixForDraw.MultiplyByMatrix(invMvp)
		}
	}
}

func (cm *ClippingManager) ensureMaskImage(ctx *ClippingContext) *ebiten.Image {
	img := cm.maskImages[ctx]
	if img == nil || img.Bounds().Dx() != cm.maskBufferSize || img.Bounds().Dy() != cm.maskBufferSize {
		if img != nil {
			img.Dispose()
		}
		img = ebiten.NewImage(cm.maskBufferSize, cm.maskBufferSize)
		cm.maskImages[ctx] = img
	}
	return img
}

// BuildDirtyMasks renders all active mask groups into per-context alpha masks.
// Call after SetupMatrixForHighPrecision, before the main draw pass.
// V1: rebuilds all IsUsing groups every frame.
func (cm *ClippingManager) BuildDirtyMasks(drawables []cubism.Drawable, textureMap map[string]*ebiten.Image) {
	if len(cm.clippingContextListForMask) == 0 {
		return
	}
	pixelSize := float32(cm.maskBufferSize)
	for _, ctx := range cm.clippingContextListForMask {
		if !ctx.IsUsing {
			continue
		}
		maskImage := cm.ensureMaskImage(ctx)
		maskImage.Fill(color.White)
		maskMat := ctx.MatrixForMask
		for _, maskIdx := range ctx.ClippingIdList {
			if int(maskIdx) >= len(drawables) {
				continue
			}
			d := drawables[maskIdx]
			tex := textureMap[d.Texture]
			if tex == nil {
				continue
			}
			texW := float32(tex.Bounds().Dx())
			texH := float32(tex.Bounds().Dy())
			verts := make([]ebiten.Vertex, len(d.VertexPositions))
			for j, p := range d.VertexPositions {
				ndcX := maskMat.Tr[0]*p.X + maskMat.Tr[4]*p.Y + maskMat.Tr[12]
				ndcY := maskMat.Tr[1]*p.X + maskMat.Tr[5]*p.Y + maskMat.Tr[13]
				verts[j] = ebiten.Vertex{
					DstX:   (ndcX + 1.0) * 0.5 * pixelSize,
					DstY:   (ndcY + 1.0) * 0.5 * pixelSize,
					SrcX:   d.VertexUvs[j].X * texW,
					SrcY:   (1.0 - d.VertexUvs[j].Y) * texH,
					ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1,
				}
			}
			op := &ebiten.DrawTrianglesOptions{
				Blend: ebiten.Blend{
					BlendFactorSourceRGB:        ebiten.BlendFactorZero,
					BlendFactorSourceAlpha:      ebiten.BlendFactorZero,
					BlendFactorDestinationRGB:   ebiten.BlendFactorOneMinusSourceAlpha,
					BlendFactorDestinationAlpha: ebiten.BlendFactorOneMinusSourceAlpha,
					BlendOperationRGB:           ebiten.BlendOperationAdd,
					BlendOperationAlpha:         ebiten.BlendOperationAdd,
				},
			}
			maskImage.DrawTriangles(verts, d.VertexIndices, tex, op)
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

// GetMaskImage returns the alpha mask image for the given clipping context.
func (cm *ClippingManager) GetMaskImage(ctx *ClippingContext) *ebiten.Image {
	if ctx == nil {
		return nil
	}
	return cm.maskImages[ctx]
}

// Close releases mask images owned by the clipping manager.
func (cm *ClippingManager) Close() {
	for ctx, img := range cm.maskImages {
		if img != nil {
			img.Dispose()
		}
		delete(cm.maskImages, ctx)
	}
}

// GetClipContext implements ClippingBackend.
func (cm *ClippingManager) GetClipContext(drawableIndex int) *ClippingContext {
	list := cm.GetClippingContextListForDraw()
	if drawableIndex >= 0 && drawableIndex < len(list) {
		return list[drawableIndex]
	}
	return nil
}

// GetClipContextForOffscreen implements ClippingBackend.
func (cm *ClippingManager) GetClipContextForOffscreen(offscreenIndex int) *ClippingContext {
	list := cm.GetClippingContextListForOffscreen()
	if offscreenIndex >= 0 && offscreenIndex < len(list) {
		return list[offscreenIndex]
	}
	return nil
}
