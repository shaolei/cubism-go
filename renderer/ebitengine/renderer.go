package renderer

import (
	_ "embed"
	"image"
	"image/color"
	_ "image/png"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/shaolei/cubism-go"
	"github.com/shaolei/cubism-go/internal/core/offscreen"
	cubismmath "github.com/shaolei/cubism-go/internal/math"
	"github.com/shaolei/cubism-go/renderer/utils"
)

// PremultipliedAlpha 配置是否启用 Premultiplied Alpha
// 当纹理已经是预乘格式时，应设为 true 以获得正确的混合效果
var PremultipliedAlpha = true

//go:embed shader.kage
var shaderSrc []byte

//go:embed mask.kage
var maskShaderSrc []byte

type Renderer struct {
	// 渲染目标
	fb, mb, surface *ebiten.Image
	// 纹理映射 (路径 -> *ebiten.Image)
	textureMap map[string]*ebiten.Image

	// 模型数据
	model      *cubism.Model
	drawables  []cubism.Drawable
	offscreens []offscreen.Offscreen

	// 顶点缓存
	vertices [][]ebiten.Vertex

	// 着色器
	shader    *ebiten.Shader
	maskShader *ebiten.Shader

	// 遮罩管理（双缓冲：当前帧写入 writeTextures，采样 readTextures）
	drawableClippingManager  *ClippingManager
	offscreenClippingManager *ClippingManager
	maskTexturesWrite        []*ebiten.Image // 当前帧渲染到的遮罩纹理
	maskTexturesRead         []*ebiten.Image // 当前帧采样的遮罩纹理（上一帧渲染的）
	maskBufferCount          int

	// 离屏管理
	offscreenManager  *OffscreenManager
	offscreenTextures map[int]*RenderTarget

	// 渲染状态
	mvpMatrix        *cubismmath.Matrix44
	sortedIndices    []int
	currentOffscreen *offscreen.Offscreen
	currentFBO       *ebiten.Image
	modelRootFBO     *ebiten.Image
	ppu              float32 // PixelsPerUnit，用于遮罩矩阵计算

	// 用于最终绘制的矩形区域
	final image.Rectangle
}

// NewRenderer 创建一个新的渲染器
func NewRenderer(model *cubism.Model) (r *Renderer, err error) {
	modelPtr := model.GetMoc().ModelPtr
	core := model.GetCore()
	size, _, ppu := core.GetCanvasInfo(modelPtr)

	// 加载纹理（支持 Premultiplied Alpha 转换）
	m := make(map[string]*ebiten.Image)
	ts := model.GetTextures()
	for _, t := range ts {
		img, err := LoadPremultipliedTexture(t)
		if err != nil {
			return nil, err
		}
		m[t] = img
	}

	// 编译着色器
	shader, err := ebiten.NewShader(shaderSrc)
	if err != nil {
		return nil, err
	}
	maskShader, err := ebiten.NewShader(maskShaderSrc)
	if err != nil {
		return nil, err
	}

	r = &Renderer{
		fb:                ebiten.NewImage(int(size.X), int(size.Y)),
		mb:                ebiten.NewImage(int(size.X), int(size.Y)),
		surface:           ebiten.NewImage(int(size.X), int(size.Y)),
		textureMap:        m,
		model:             model,
		shader:            shader,
		maskShader:        maskShader,
		mvpMatrix:         cubismmath.NewMatrix44(),
		ppu:               ppu,
		offscreenTextures: make(map[int]*RenderTarget),
	}

	// 初始化遮罩管理器
	maskBufferCount := 1
	if model.GetVersion() >= 40 {
		maskBufferCount = 2
	}

	r.drawableClippingManager = NewClippingManager()
	r.drawableClippingManager.Initialize(model.GetCubismUserModel(), maskBufferCount, ObjectTypeDrawable)
	maskSize := r.drawableClippingManager.GetMaskBufferSize()
	r.maskBufferCount = maskBufferCount
	// 双缓冲遮罩纹理：write 用于当前帧渲染，read 用于当前帧采样（上一帧渲染的）
	r.maskTexturesWrite = make([]*ebiten.Image, maskBufferCount)
	r.maskTexturesRead = make([]*ebiten.Image, maskBufferCount)
	for i := 0; i < maskBufferCount; i++ {
		r.maskTexturesWrite[i] = ebiten.NewImage(maskSize, maskSize)
		r.maskTexturesRead[i] = ebiten.NewImage(maskSize, maskSize)
	}

	r.offscreenClippingManager = NewClippingManager()
	r.offscreenClippingManager.Initialize(model.GetCubismUserModel(), maskBufferCount, ObjectTypeOffscreen)

	// 初始化离屏管理器
	r.offscreenManager = NewOffscreenManager()

	// 缓存模型数据
	r.drawables = model.GetDrawables()
	r.offscreens = model.GetOffscreens()
	r.sortedIndices = model.GetSortedIndices()

	// 初始化高精度遮罩计算（首次加载时调用一次）
	// Ebiten 使用 OpenGL 后端，对应官方 OpenGL 渲染器，isRightHanded 传 false
	r.drawableClippingManager.SetupMatrixForHighPrecision(model.GetCubismModel(), false, ObjectTypeDrawable, nil, ppu)
	r.offscreenClippingManager.SetupMatrixForHighPrecision(model.GetCubismModel(), false, ObjectTypeOffscreen, nil, ppu)

	return r, nil
}

// Update 更新渲染器状态（每帧调用）
func (r *Renderer) Update() error {
	r.model.Update(1.0 / float64(ebiten.TPS()))
	r.drawables = r.model.GetDrawables()
	r.offscreens = r.model.GetOffscreens()


	// 构建混合排序索引（drawable + offscreen），与官方 SDK 一致
	drawableCount := len(r.drawables)
	offscreenCount := len(r.offscreens)
	totalCount := drawableCount + offscreenCount
	if totalCount > 0 {
		renderOrders := r.model.GetRenderOrders()
		type orderEntry struct {
			index       int
			order       int32
			isOffscreen bool
		}
		entries := make([]orderEntry, totalCount)
		for i := 0; i < totalCount; i++ {
			if i < drawableCount {
				entries[i] = orderEntry{index: i, order: renderOrders[i], isOffscreen: false}
			} else {
				entries[i] = orderEntry{index: i - drawableCount, order: renderOrders[i], isOffscreen: true}
			}
		}
		// 按 render order 升序排序（先绘制的 order 值小）
		for i := 0; i < len(entries); i++ {
			for j := i + 1; j < len(entries); j++ {
				if entries[j].order < entries[i].order {
					entries[i], entries[j] = entries[j], entries[i]
				}
			}
		}
		r.sortedIndices = make([]int, totalCount)
		for i, e := range entries {
			if e.isOffscreen {
				r.sortedIndices[i] = drawableCount + e.index
			} else {
				r.sortedIndices[i] = e.index
			}
		}
	} else {
		r.sortedIndices = nil
	}

	// 获取动态标志用于增量更新
	dynamicFlags := r.model.GetCubismModel().GetDynamicFlags()

	// 检查是否需要更新高精度遮罩（当顶点位置变化时需要重新计算）
	vertexPositionsDidChange := false
	for i := range r.drawables {
		if dynamicFlags[i].VertexPositionsDidChange {
			vertexPositionsDidChange = true
			break
		}
	}

	// 每帧重新计算高精度遮罩矩阵（与官方 SDK 一致）
	// 即使顶点位置未变化，遮罩的使用状态（IsUsing）和包围盒也可能需要更新
	r.drawableClippingManager.SetupMatrixForHighPrecision(r.model.GetCubismModel(), false, ObjectTypeDrawable, nil, r.ppu)
	r.offscreenClippingManager.SetupMatrixForHighPrecision(r.model.GetCubismModel(), false, ObjectTypeOffscreen, nil, r.ppu)

	// 增量更新顶点缓存：仅当顶点位置变化时才重新计算
	// 应用 MVP 矩阵将模型坐标变换到屏幕像素坐标
	surfaceW := float32(r.surface.Bounds().Dx())
	surfaceH := float32(r.surface.Bounds().Dy())
	mvp := r.mvpMatrix

	// 确保 vertices 缓存已初始化
	if r.vertices == nil || len(r.vertices) != len(r.drawables) {
		r.vertices = make([][]ebiten.Vertex, len(r.drawables))
	}

	for i, d := range r.drawables {
		// 仅当顶点位置变化或首次初始化时才重建顶点数据
		if vertexPositionsDidChange || r.vertices[i] == nil || len(r.vertices[i]) != len(d.VertexPositions) {
			v := make([]ebiten.Vertex, len(d.VertexPositions))
			for j := range d.VertexPositions {
				// 应用 MVP 矩阵变换模型坐标
				transformed := mvp.MultiplyVec2(cubismmath.Vector2{
					X: d.VertexPositions[j].X,
					Y: d.VertexPositions[j].Y,
				})

				// 将变换后的 NDC 坐标 [-1,1] 映射到屏幕像素坐标
				// Live2D 使用 Y 轴向上的坐标系，而 Ebiten 像素坐标 Y 轴向下
				// 因此 Y 需要翻转：(1 - ndcY) * H / 2
				x := (transformed.X + 1) * surfaceW / 2
				y := (1.0 - transformed.Y) * surfaceH / 2

				u := d.VertexUvs[j].X * float32(r.textureMap[d.Texture].Bounds().Dx())
				// Live2D Core SDK 的 UV 原点为左下（Y 向上），Ebiten imageSrc0At 原点为左上（Y 向下），需要翻转 V
				vVal := (1.0 - d.VertexUvs[j].Y) * float32(r.textureMap[d.Texture].Bounds().Dy())
				v[j] = ebiten.Vertex{
					DstX:   x,
					DstY:   y,
					SrcX:   u,
					SrcY:   vVal,
					// 将原始模型坐标存入 ColorR/G，供 shader 进行遮罩/混合计算
					ColorR: d.VertexPositions[j].X,
					ColorG: d.VertexPositions[j].Y,
					ColorB: 0,
					ColorA: 0,
				}
			}
			r.vertices[i] = v
		}
	}

	return nil
}

// DrawOption 绘制选项
type DrawOption struct {
	hidden     bool
	scale      float64
	x, y       float64
	background color.Color
}

// WithHidden 隐藏最终输出（用于离屏渲染）
func WithHidden() func(*DrawOption) {
	return func(o *DrawOption) {
		o.hidden = true
	}
}

// WithScale 设置缩放
func WithScale(scale float64) func(*DrawOption) {
	return func(o *DrawOption) {
		o.scale = scale
	}
}

// WithPosition 设置位置
func WithPosition(x, y float64) func(*DrawOption) {
	return func(o *DrawOption) {
		o.x = x
		o.y = y
	}
}

// WithBackground 设置背景色
func WithBackground(c color.Color) func(*DrawOption) {
	return func(o *DrawOption) {
		o.background = c
	}
}

// Draw 执行绘制
func (r *Renderer) Draw(screen *ebiten.Image, opts ...func(*DrawOption)) {
	// 双缓冲：填充写纹理为 alpha=1（遮罩内全部可见），
	// swap 后变为读纹理，解决 Ebiten 延迟渲染导致同一帧内无法读取遮罩的问题
	for i := 0; i < r.maskBufferCount; i++ {
		r.maskTexturesWrite[i].Fill(color.RGBA{0, 0, 0, 255})
	}
	r.maskTexturesWrite, r.maskTexturesRead = r.maskTexturesRead, r.maskTexturesWrite

	opt := &DrawOption{
		hidden:     false,
		scale:      1,
		x:          0,
		y:          0,
		background: color.Transparent,
	}
	for _, o := range opts {
		o(opt)
	}

	// 计算最终变换
	lastOptions := &ebiten.DrawImageOptions{}
	screenWidth, screenHeight := float64(screen.Bounds().Dx()), float64(screen.Bounds().Dy())
	surfaceWidth, surfaceHeight := float64(r.surface.Bounds().Dx()), float64(r.surface.Bounds().Dy())
	lastOptions.GeoM.Scale(screenHeight/screenWidth, 1)
	lastOptions.GeoM.Scale(screenWidth/surfaceWidth, screenHeight/surfaceHeight)
	lastOptions.GeoM.Scale(opt.scale, opt.scale)
	width := screenWidth * (screenHeight / screenWidth) * opt.scale
	height := screenHeight * opt.scale
	x := screenWidth/2 - width/2 + opt.x
	y := screenHeight/2 - height/2 + opt.y
	lastOptions.GeoM.Translate(x, y)
	r.final = image.Rect(int(x), int(y), int(x+width), int(y+height))
	lastOptions.ColorScale.SetA(r.model.GetOpacity())

	if opt.hidden {
		return
	}

	// 清空画布
	r.surface.Fill(opt.background)
	r.modelRootFBO = r.surface
	r.currentFBO = r.surface

	// 执行完整绘制流程（包含 Offscreen 嵌套）
	r.drawObjects()

	// 提交所有未完成的离屏
	for r.currentOffscreen != nil {
		r.submitDrawToParentOffscreen(-1, -1)
	}

	// 释放多余的离屏纹理
	r.offscreenManager.ReleaseStaleRenderTextures()

	// 最终输出到屏幕
	screen.DrawImage(r.surface, lastOptions)

	// 渲染完成后重置动态标志，为下一帧做准备
	r.model.GetCore().ResetDrawableDynamicFlags(r.model.GetMoc().ModelPtr)
}

// ========== 核心绘制循环 ==========

// drawObjects 按渲染顺序绘制所有对象
func (r *Renderer) drawObjects() {
	r.currentOffscreen = nil
	r.currentFBO = r.surface

	for _, idx := range r.sortedIndices {
		if idx < len(r.drawables) {
			r.drawDrawable(idx)
		} else {
			offscreenIdx := idx - len(r.drawables)
			if offscreenIdx < len(r.offscreens) {
				r.addOffscreen(offscreenIdx)
			}
		}
	}
}

// drawDrawable 绘制单个 Drawable
func (r *Renderer) drawDrawable(index int) {
	d := r.drawables[index]
	if !d.DynamicFlag.IsVisible {
		return
	}

	// 背面剔除检查
	// ConstantFlag.IsDoubleSided = true 表示双面渲染，无需 culling
	// ConstantFlag.IsDoubleSided = false 表示单面渲染，需要 culling
	if !d.ConstantFlag.IsDoubleSided {
		// 单面渲染，需要背面剔除
		if d.Opacity <= 0 {
			return
		}
		// 真正的背面剔除：检查大部分三角形是否为背面
		// 注意：ShouldCullDrawable 基于屏幕坐标系（Y 向下）判断，
		// 因此需要将 Live2D 模型坐标（Y 向上）的 Y 轴取反
		vx := make([]float32, len(d.VertexPositions))
		vy := make([]float32, len(d.VertexPositions))
		for i, p := range d.VertexPositions {
			vx[i] = p.X
			vy[i] = -p.Y
		}
		if cubismmath.ShouldCullDrawable(vx, vy, d.VertexIndices) {
			return
		}
	}

	// 处理与当前离屏的父子关系
	if r.currentOffscreen != nil {
		ownerIdx := r.currentOffscreen.OwnerPartIndex
		parentIdx := r.model.GetCore().GetDrawableParentPartIndex(r.model.GetMoc().ModelPtr, int32(index))
		isChild := false
		p := parentIdx
		for p != -1 {
			if p == ownerIdx {
				isChild = true
				break
			}
			p = r.model.GetCore().GetPartParentPartIndex(r.model.GetMoc().ModelPtr, p)
		}
		if !isChild {
			r.submitDrawToParentOffscreen(index, ObjectTypeDrawable)
		}
	}

	// 获取遮罩上下文
	var clipCtx *ClippingContext
	if r.drawableClippingManager != nil {
		list := r.drawableClippingManager.GetClippingContextListForDraw()
		if index < len(list) {
			clipCtx = list[index]
		}
	}

	// 高精度遮罩：绘制遮罩形状
	if clipCtx != nil && clipCtx.IsUsing {
		r.renderMaskForDrawable(clipCtx)
	}

	// 绘制 Drawable 本身
	r.renderDrawableMesh(index, clipCtx)
}

// renderMaskForDrawable 为 Drawable 绘制遮罩形状（与 Offscreen 版本类似）
func (r *Renderer) renderMaskForDrawable(ctx *ClippingContext) {
	maskTex := r.getDrawableMaskBuffer(ctx.BufferIndex)
	if maskTex == nil {
		return
	}
	prevFBO := r.currentFBO
	r.currentFBO = maskTex

	// 多张遮罩可能共享同一张纹理，因此每张纹理每帧只清除一次
	flags := r.drawableClippingManager.GetClearedMaskFlags()
	if !flags[ctx.BufferIndex] {
		// 清除为透明（alpha=0），表示未遮罩区域
		maskTex.Fill(color.RGBA{0, 0, 0, 0})
		flags[ctx.BufferIndex] = true
	}

	// 渲染遮罩形状到遮罩纹理
	for _, maskIdx := range ctx.ClippingIdList {
		r.renderMaskShape(int(maskIdx), ctx)
	}
	r.currentFBO = prevFBO
}

// renderDrawableMesh 绘制 Drawable 网格
func (r *Renderer) renderDrawableMesh(index int, clipCtx *ClippingContext) {
	d := r.drawables[index]
	tex := r.textureMap[d.Texture]
	verts := r.vertices[index]

	// 在 CPU 端计算遮罩采样坐标，存入 Custom0/Custom1
	// 使用 MatrixForMask（与遮罩渲染相同的矩阵），确保采样坐标与渲染坐标一致
	if clipCtx != nil && clipCtx.IsUsing {
		maskSize := float32(r.drawableClippingManager.GetMaskBufferSize())
		maskMat := clipCtx.MatrixForMask
		newVerts := make([]ebiten.Vertex, len(verts))
		copy(newVerts, verts)
		for j, p := range d.VertexPositions {
			// 用 MatrixForMask 变换到 NDC（与遮罩渲染一致）
			ndcX := maskMat.Tr[0]*p.X + maskMat.Tr[4]*p.Y + maskMat.Tr[12]
			ndcY := maskMat.Tr[1]*p.X + maskMat.Tr[5]*p.Y + maskMat.Tr[13]
			// NDC [-1,1] 映射到像素坐标 [0, maskSize]，Y 翻转
			maskU := (ndcX + 1.0) * maskSize / 2.0
			maskV := (1.0 - ndcY) * maskSize / 2.0
			// Clamp 到纹理范围，超出部分采样边缘（与 GL_CLAMP_TO_EDGE 行为一致）
			if maskU < 0 { maskU = 0 }
			if maskU > maskSize { maskU = maskSize }
			if maskV < 0 { maskV = 0 }
			if maskV > maskSize { maskV = maskSize }
			newVerts[j].Custom0 = maskU
			newVerts[j].Custom1 = maskV
		}
		verts = newVerts
	}

	op := &ebiten.DrawTrianglesShaderOptions{}
	op.Images[0] = tex

	// MVP 矩阵和尺寸信息（用于着色器坐标转换和将来的顶点变换优化）
	surfaceW := float32(r.surface.Bounds().Dx())
	surfaceH := float32(r.surface.Bounds().Dy())

	uniforms := map[string]interface{}{
		"U_baseColor":     []float32{1, 1, 1, d.Opacity},
		"U_multiplyColor": d.MultiplyColor[:],
		"U_screenColor":   d.ScreenColor[:],
		"U_hasMask":       float32(0),
		"U_invertMask":    float32(0),
		"U_channelFlag":   []float32{0, 0, 0, 0},
		"U_maskSize":      []float32{0, 0},
		// MVP 矩阵（仅用于混合模式坐标计算）
		"MVP0": r.mvpMatrix.Col(0),
		"MVP1": r.mvpMatrix.Col(1),
		"MVP2": r.mvpMatrix.Col(2),
		"MVP3": r.mvpMatrix.Col(3),
		"USurfaceSize": []float32{surfaceW, surfaceH},
		// 矩阵 Uniform 也要设置默认值（即使不用遮罩也要传，避免未定义行为）
		"G0": []float32{1, 0, 0, 0},
		"G1": []float32{0, 1, 0, 0},
		"G2": []float32{0, 0, 1, 0},
		"G3": []float32{0, 0, 0, 1},
	}
	if clipCtx != nil && clipCtx.IsUsing {
		// 使用双缓冲：采样上一帧渲染的遮罩纹理
		op.Images[1] = r.getReadableMaskBuffer(clipCtx.BufferIndex)
		uniforms["U_hasMask"] = float32(1)
		uniforms["U_invertMask"] = float32(boolToInt(d.ConstantFlag.IsInvertedMask))
		uniforms["U_channelFlag"] = []float32{
			r.drawableClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).R,
			r.drawableClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).G,
			r.drawableClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).B,
			r.drawableClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).A,
		}
		maskSize := float32(r.drawableClippingManager.GetMaskBufferSize())
		uniforms["U_maskSize"] = []float32{maskSize, maskSize}
		// 设置遮罩矩阵
		clipMat := clipCtx.MatrixForDraw
		uniforms["G0"] = clipMat.Col(0)
		uniforms["G1"] = clipMat.Col(1)
		uniforms["G2"] = clipMat.Col(2)
		uniforms["G3"] = clipMat.Col(3)
	}
	// 混合模式
	colorBlend := d.BlendMode & 0xFF
	alphaBlend := (d.BlendMode >> 8) & 0xFF
	blendModeEncoded := (colorBlend << 16) | alphaBlend
	uniforms["U_blendMode"] = float32(blendModeEncoded)

	if blendModeEncoded != 0 && r.currentOffscreen != nil {
		rt := r.offscreenTextures[r.currentOffscreen.Index]
		if rt != nil {
			op.Images[2] = rt.Image
		}
	}

	op.Uniforms = uniforms
	op.Blend = ebiten.BlendSourceOver

	target := r.currentFBO
	if target == nil {
		target = r.surface
	}
	target.DrawTrianglesShader(verts, d.VertexIndices, r.shader, op)
}

// renderMaskShape 绘制单个遮罩形状
// 使用 DrawTriangles 将遮罩形状渲染到遮罩纹理
// 遮罩纹理使用 alpha 通道存储遮罩形状：
//   alpha = 1 表示遮罩形状区域（在遮罩内）
//   alpha = 0 表示外部区域（在遮罩外）
// 适配 Ebiten 的 premultiplied alpha 格式
func (r *Renderer) renderMaskShape(index int, ctx *ClippingContext) {
	d := r.drawables[index]
	tex := r.textureMap[d.Texture]
	maskSize := float32(r.drawableClippingManager.GetMaskBufferSize())

	// 在 CPU 端使用 MatrixForMask 将模型坐标变换到遮罩纹理的像素坐标
	verts := make([]ebiten.Vertex, len(d.VertexPositions))
	for i, p := range d.VertexPositions {
		ndcX := ctx.MatrixForMask.Tr[0]*p.X + ctx.MatrixForMask.Tr[4]*p.Y + ctx.MatrixForMask.Tr[12]
		ndcY := ctx.MatrixForMask.Tr[1]*p.X + ctx.MatrixForMask.Tr[5]*p.Y + ctx.MatrixForMask.Tr[13]
		pixelX := (ndcX + 1.0) * maskSize / 2.0
		pixelY := (1.0 - ndcY) * maskSize / 2.0

		verts[i] = ebiten.Vertex{
			DstX:   pixelX,
			DstY:   pixelY,
			SrcX:   d.VertexUvs[i].X * float32(tex.Bounds().Dx()),
			SrcY:   (1.0 - d.VertexUvs[i].Y) * float32(tex.Bounds().Dy()),
			// 使用纹理的 alpha 通道作为遮罩形状
			// ColorR/G/B = 0, ColorA = 1 → 输出 alpha = texAlpha * 1
			ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1,
		}
	}

	op := &ebiten.DrawTrianglesShaderOptions{}
	op.Images[0] = tex
	op.Blend = ebiten.BlendSourceOver
	r.currentFBO.DrawTrianglesShader(verts, d.VertexIndices, r.maskShader, op)
}

// renderMaskBoundingBox 在遮罩纹理上渲染遮罩形状的包围盒为实心矩形
func (r *Renderer) renderMaskBoundingBox(maskIdx int32, ctx *ClippingContext) {
	d := r.drawables[maskIdx]
	maskSize := float32(r.drawableClippingManager.GetMaskBufferSize())
	maskMat := ctx.MatrixForMask

	// 计算遮罩形状在遮罩纹理上的像素包围盒
	minX, minY := float32(1e9), float32(1e9)
	maxX, maxY := float32(-1e9), float32(-1e9)
	for _, p := range d.VertexPositions {
		ndcX := maskMat.Tr[0]*p.X + maskMat.Tr[4]*p.Y + maskMat.Tr[12]
		ndcY := maskMat.Tr[1]*p.X + maskMat.Tr[5]*p.Y + maskMat.Tr[13]
		px := (ndcX + 1.0) * maskSize / 2.0
		py := (1.0 - ndcY) * maskSize / 2.0
		if px < minX { minX = px }
		if px > maxX { maxX = px }
		if py < minY { minY = py }
		if py > maxY { maxY = py }
	}

	// Clamp 到遮罩纹理范围
	if minX < 0 { minX = 0 }
	if minY < 0 { minY = 0 }
	if maxX > maskSize { maxX = maskSize }
	if maxY > maskSize { maxY = maskSize }

	// 渲染实心矩形，alpha=1
	whiteTex := ebiten.NewImage(1, 1)
	whiteTex.Fill(color.RGBA{0, 0, 0, 255})

	verts := []ebiten.Vertex{
		{DstX: minX, DstY: minY, SrcX: 0, SrcY: 0, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: maxX, DstY: minY, SrcX: 1, SrcY: 0, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: minX, DstY: maxY, SrcX: 0, SrcY: 1, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: maxX, DstY: maxY, SrcX: 1, SrcY: 1, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
	}
	indices := []uint16{0, 1, 2, 2, 1, 3}

	op := &ebiten.DrawTrianglesOptions{}
	op.Blend = ebiten.BlendSourceOver
	r.currentFBO.DrawTriangles(verts, indices, whiteTex, op)
}

// renderMaskExpandedBounds 用 DrawTriangles（非 shader）渲染扩展包围盒实心矩形
// DrawTriangles 已验证可在遮罩纹理上工作
func (r *Renderer) renderMaskExpandedBounds(ctx *ClippingContext) {
	maskSize := float32(r.drawableClippingManager.GetMaskBufferSize())
	maskMat := ctx.MatrixForMask
	bounds := ctx.AllClippedDrawRect

	corners := [][2]float32{
		{bounds.X, bounds.Y},
		{bounds.X + bounds.Width, bounds.Y},
		{bounds.X, bounds.Y + bounds.Height},
		{bounds.X + bounds.Width, bounds.Y + bounds.Height},
	}
	minX, minY := float32(1e9), float32(1e9)
	maxX, maxY := float32(-1e9), float32(-1e9)
	for _, c := range corners {
		ndcX := maskMat.Tr[0]*c[0] + maskMat.Tr[4]*c[1] + maskMat.Tr[12]
		ndcY := maskMat.Tr[1]*c[0] + maskMat.Tr[5]*c[1] + maskMat.Tr[13]
		px := (ndcX + 1.0) * maskSize / 2.0
		py := (1.0 - ndcY) * maskSize / 2.0
		if px < minX { minX = px }
		if px > maxX { maxX = px }
		if py < minY { minY = py }
		if py > maxY { maxY = py }
	}
	if minX < 0 { minX = 0 }
	if minY < 0 { minY = 0 }
	if maxX > maskSize { maxX = maskSize }
	if maxY > maskSize { maxY = maskSize }

	whiteTex := ebiten.NewImage(1, 1)
	whiteTex.Fill(color.RGBA{0, 0, 0, 255})
	verts := []ebiten.Vertex{
		{DstX: minX, DstY: minY, SrcX: 0, SrcY: 0, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: maxX, DstY: minY, SrcX: 1, SrcY: 0, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: minX, DstY: maxY, SrcX: 0, SrcY: 1, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: maxX, DstY: maxY, SrcX: 1, SrcY: 1, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
	}
	op := &ebiten.DrawTrianglesOptions{}
	op.Blend = ebiten.Blend{
		BlendFactorSourceRGB:        ebiten.BlendFactorOne,
		BlendFactorDestinationRGB:   ebiten.BlendFactorZero,
		BlendFactorSourceAlpha:      ebiten.BlendFactorOne,
		BlendFactorDestinationAlpha: ebiten.BlendFactorZero,
	}
	r.currentFBO.DrawTriangles(verts, []uint16{0, 1, 2, 2, 1, 3}, whiteTex, op)
}

// renderMaskLayoutRect 在遮罩纹理上渲染一个实心矩形，覆盖整个布局区域
// 这确保遮罩纹理在遮罩形状区域内有 alpha=1，使被裁剪的 drawable 在遮罩形状内可见
func (r *Renderer) renderMaskLayoutRect(ctx *ClippingContext) {
	maskSize := float32(r.drawableClippingManager.GetMaskBufferSize())
	layout := ctx.LayoutBounds

	// 布局区域的像素坐标
	x0 := layout.X * maskSize
	y0 := (1.0 - layout.Y - layout.Height) * maskSize // Y 翻转
	x1 := (layout.X + layout.Width) * maskSize
	y1 := (1.0 - layout.Y) * maskSize

	// 创建一个 1x1 白色纹理作为源
	whiteTex := ebiten.NewImage(1, 1)
	whiteTex.Fill(color.RGBA{255, 255, 255, 255})

	verts := []ebiten.Vertex{
		{DstX: x0, DstY: y0, SrcX: 0, SrcY: 0, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: x1, DstY: y0, SrcX: 1, SrcY: 0, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: x0, DstY: y1, SrcX: 0, SrcY: 1, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
		{DstX: x1, DstY: y1, SrcX: 1, SrcY: 1, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 1},
	}
	indices := []uint16{0, 1, 2, 2, 1, 3}

	op := &ebiten.DrawTrianglesOptions{}
	op.Blend = ebiten.BlendSourceOver
	r.currentFBO.DrawTriangles(verts, indices, whiteTex, op)
}

// ========== Offscreen 嵌套渲染 ==========

// addOffscreen 开始一个离屏渲染过程
func (r *Renderer) addOffscreen(offscreenIndex int) {
	if r.currentOffscreen != nil && r.currentOffscreen.Index != offscreenIndex {
		if !r.isParentOfCurrentOffscreen(offscreenIndex) {
			r.submitDrawToParentOffscreen(offscreenIndex, ObjectTypeOffscreen)
		}
	}
	offscreen := &r.offscreens[offscreenIndex]

	// 背面剔除检查
	// Offscreen 的 culling 通过 IsCulling() 方法获取
	if offscreen.IsCulling() && offscreen.Opacity <= 0 {
		return
	}

	rt, exists := r.offscreenTextures[offscreenIndex]
	if !exists {
		rt = r.offscreenManager.GetOffscreenRenderTarget(r.surface.Bounds().Dx(), r.surface.Bounds().Dy())
		r.offscreenTextures[offscreenIndex] = rt
		rt.OffscreenIndex = offscreenIndex
	}
	if rt.Width != r.surface.Bounds().Dx() || rt.Height != r.surface.Bounds().Dy() {
		r.offscreenManager.StopUsingRenderTarget(rt)
		rt = r.offscreenManager.GetOffscreenRenderTarget(r.surface.Bounds().Dx(), r.surface.Bounds().Dy())
		r.offscreenTextures[offscreenIndex] = rt
		rt.OffscreenIndex = offscreenIndex
	}

	oldOffscreen := r.currentOffscreen
	var oldFBO *ebiten.Image
	if oldOffscreen != nil {
		if oldRT := r.offscreenTextures[oldOffscreen.Index]; oldRT != nil {
			oldFBO = oldRT.Image
		}
	}
	if oldFBO == nil {
		oldFBO = r.modelRootFBO
	}
	rt.OldTarget = &RenderTarget{Image: oldFBO}

	r.currentOffscreen = offscreen
	r.currentFBO = rt.Image
	rt.Image.Clear()
}

// isParentOfCurrentOffscreen 检查给定 offscreen 索引是否是当前 offscreen 的父级
func (r *Renderer) isParentOfCurrentOffscreen(offscreenIndex int) bool {
	if r.currentOffscreen == nil {
		return false
	}
	ownerIdx := r.offscreens[offscreenIndex].OwnerPartIndex
	currentOwner := r.currentOffscreen.OwnerPartIndex
	p := r.model.GetCore().GetPartParentPartIndex(r.model.GetMoc().ModelPtr, ownerIdx)
	for p != -1 {
		if p == currentOwner {
			return true
		}
		p = r.model.GetCore().GetPartParentPartIndex(r.model.GetMoc().ModelPtr, p)
	}
	return false
}

// submitDrawToParentOffscreen 将当前离屏的绘制结果提交到其父级（或根目标）
// 使用循环替代递归，避免 drawOffscreen 恢复状态后导致的无限递归
func (r *Renderer) submitDrawToParentOffscreen(childIndex int, childType int) {
	for r.currentOffscreen != nil && r.currentOffscreen.Index != childIndex {
		currentOwner := r.currentOffscreen.OwnerPartIndex
		var targetParent int32 = -1
		switch childType {
		case ObjectTypeDrawable:
			targetParent = r.model.GetCore().GetDrawableParentPartIndex(r.model.GetMoc().ModelPtr, int32(childIndex))
		case ObjectTypeOffscreen:
			targetParent = r.model.GetCore().GetPartParentPartIndex(r.model.GetMoc().ModelPtr, r.offscreens[childIndex].OwnerPartIndex)
		}
		p := targetParent
		isChild := false
		for p != -1 {
			if p == currentOwner {
				isChild = true
				break
			}
			p = r.model.GetCore().GetPartParentPartIndex(r.model.GetMoc().ModelPtr, p)
		}
		if isChild {
			return
		}
		r.drawOffscreen(r.currentOffscreen)
	}
}

// drawOffscreen 将离屏渲染目标的内容绘制到其父目标（或根目标）
func (r *Renderer) drawOffscreen(offscreen *offscreen.Offscreen) {
	if offscreen == nil {
		return
	}
	rt, exists := r.offscreenTextures[offscreen.Index]
	if !exists {
		return
	}

	var clipCtx *ClippingContext
	if r.offscreenClippingManager != nil {
		list := r.offscreenClippingManager.GetClippingContextListForOffscreen()
		if offscreen.Index < len(list) {
			clipCtx = list[offscreen.Index]
		}
	}
	if clipCtx != nil && clipCtx.IsUsing {
		r.renderMaskForOffscreen(clipCtx)
	}

	oldTarget := rt.OldTarget
	if oldTarget != nil {
		r.currentFBO = oldTarget.Image
	} else {
		r.currentFBO = r.surface
	}
	r.currentOffscreen = offscreen.ParentOffscreen

	r.renderOffscreenMesh(offscreen, clipCtx)
}

// renderMaskForOffscreen 为离屏绘制遮罩形状
func (r *Renderer) renderMaskForOffscreen(ctx *ClippingContext) {
	maskTex := r.getOffscreenMaskBuffer(ctx.BufferIndex)
	if maskTex == nil {
		return
	}
	prevFBO := r.currentFBO
	r.currentFBO = maskTex

	// 多张遮罩可能共享同一张纹理的不同通道，因此每张纹理每帧只清除一次
	flags := r.offscreenClippingManager.GetClearedMaskFlags()
	if !flags[ctx.BufferIndex] {
		maskTex.Fill(color.RGBA{255, 255, 255, 255})
		flags[ctx.BufferIndex] = true
	}

	// 始终渲染所有遮罩形状
	for _, maskIdx := range ctx.ClippingIdList {
		r.renderMaskShape(int(maskIdx), ctx)
	}
	r.currentFBO = prevFBO
}

// renderOffscreenMesh 将离屏纹理绘制到父目标
func (r *Renderer) renderOffscreenMesh(offscreen *offscreen.Offscreen, clipCtx *ClippingContext) {
	rt := r.offscreenTextures[offscreen.Index]
	if rt == nil {
		return
	}
	w, h := float32(rt.Width), float32(rt.Height)

	// Offscreen 的 MatrixForDraw 已乘过 MVP^{-1}，因此 shader 中 color.xy 需要传入 NDC。
	// 根据 Ebiten Image 的投影关系，像素坐标对应 NDC 如下：
	//   (0,0) 左上 -> (-1, 1)    (w,0) 右上 -> (1, 1)
	//   (0,h) 左下 -> (-1, -1)   (w,h) 右下 -> (1, -1)
	verts := []ebiten.Vertex{
		{DstX: 0, DstY: 0, SrcX: 0, SrcY: 0, ColorR: -1, ColorG: 1, ColorB: 0, ColorA: 0},
		{DstX: w, DstY: 0, SrcX: w, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 0, ColorA: 0},
		{DstX: 0, DstY: h, SrcX: 0, SrcY: h, ColorR: -1, ColorG: -1, ColorB: 0, ColorA: 0},
		{DstX: w, DstY: h, SrcX: w, SrcY: h, ColorR: 1, ColorG: -1, ColorB: 0, ColorA: 0},
	}
	indices := []uint16{0, 1, 2, 2, 1, 3}

	op := &ebiten.DrawTrianglesShaderOptions{}
	op.Images[0] = rt.Image

	target := r.currentFBO
	if target == nil {
		target = r.surface
	}
	targetW := float32(target.Bounds().Dx())
	targetH := float32(target.Bounds().Dy())

	uniforms := map[string]interface{}{
		"U_baseColor":     []float32{1, 1, 1, offscreen.Opacity},
		"U_multiplyColor": offscreen.MultiplyColor[:],
		"U_screenColor":   offscreen.ScreenColor[:],
		"U_hasMask":       float32(0),
		"U_invertMask":    float32(0),
		"U_channelFlag":   []float32{0, 0, 0, 0},
		"U_maskSize":      []float32{0, 0},
		"MVP0":            r.mvpMatrix.Col(0),
		"MVP1":            r.mvpMatrix.Col(1),
		"MVP2":            r.mvpMatrix.Col(2),
		"MVP3":            r.mvpMatrix.Col(3),
		"USurfaceSize":    []float32{targetW, targetH},
		"G0":              []float32{1, 0, 0, 0},
		"G1":              []float32{0, 1, 0, 0},
		"G2":              []float32{0, 0, 1, 0},
		"G3":              []float32{0, 0, 0, 1},
	}
	if clipCtx != nil && clipCtx.IsUsing {
		op.Images[1] = r.getOffscreenMaskBuffer(clipCtx.BufferIndex)
		uniforms["U_hasMask"] = float32(1)
		uniforms["U_invertMask"] = float32(boolToInt(offscreen.IsInvertedMask()))
		uniforms["U_channelFlag"] = []float32{
			r.offscreenClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).R,
			r.offscreenClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).G,
			r.offscreenClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).B,
			r.offscreenClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).A,
		}
		maskSize := float32(r.offscreenClippingManager.GetMaskBufferSize())
		uniforms["U_maskSize"] = []float32{maskSize, maskSize}
		uniforms["G0"] = clipCtx.MatrixForMask.Col(0)
		uniforms["G1"] = clipCtx.MatrixForMask.Col(1)
		uniforms["G2"] = clipCtx.MatrixForMask.Col(2)
		uniforms["G3"] = clipCtx.MatrixForMask.Col(3)
	}
	colorBlend := offscreen.BlendMode & 0xFF
	alphaBlend := (offscreen.BlendMode >> 8) & 0xFF
	blendModeEncoded := (colorBlend << 16) | alphaBlend
	uniforms["U_blendMode"] = float32(blendModeEncoded)

	op.Uniforms = uniforms
	op.Blend = ebiten.BlendSourceOver

	target.DrawTrianglesShader(verts, indices, r.shader, op)
}

// ========== 辅助方法 ==========

// 获取用于渲染的遮罩纹理（当前帧写入）
func (r *Renderer) getDrawableMaskBuffer(index int) *ebiten.Image {
	if index >= 0 && index < r.maskBufferCount {
		return r.maskTexturesWrite[index]
	}
	return nil
}

// 获取用于采样的遮罩纹理（上一帧渲染的，当前帧读取）
func (r *Renderer) getReadableMaskBuffer(index int) *ebiten.Image {
	if index >= 0 && index < r.maskBufferCount {
		return r.maskTexturesRead[index]
	}
	return nil
}

func (r *Renderer) getOffscreenMaskBuffer(index int) *ebiten.Image {
	return r.getDrawableMaskBuffer(index)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// IsHit 碰撞检测（保持不变）
func (r *Renderer) IsHit(x, y int, id string) (bool, error) {
	if r.final.Min.X > x || x > r.final.Max.X || r.final.Min.Y > y || y > r.final.Max.Y {
		return false, nil
	}
	d, err := r.model.GetDrawable(id)
	if err != nil {
		return false, err
	}
	var left, right, top, bottom float32
	if len(d.VertexPositions) > 0 {
		left, right = d.VertexPositions[0].X, d.VertexPositions[0].X
		top, bottom = d.VertexPositions[0].Y, d.VertexPositions[0].Y
	}
	for i := 1; i < len(d.VertexPositions); i++ {
		v := d.VertexPositions[i]
		if v.X < left {
			left = v.X
		}
		if v.X > right {
			right = v.X
		}
		if v.Y < top {
			top = v.Y
		}
		if v.Y > bottom {
			bottom = v.Y
		}
	}
	localX := utils.Normalize(float32(x), float32(r.final.Min.X), float32(r.final.Max.X))
	localY := utils.Normalize(float32(y), float32(r.final.Min.Y), float32(r.final.Max.Y)) * -1
	if left <= localX && localX <= right && top <= localY && localY <= bottom {
		return true, nil
	}
	return false, nil
}

// Get the model set in the renderer
func (r *Renderer) GetModel() *cubism.Model {
	return r.model
}

// ========== Premultiplied Alpha 支持 ==========

// LoadPremultipliedTexture 加载纹理
// 注意：Ebiten 的纹理本身就是预乘格式的（由 GPU 处理）
// 如果 PremultipliedAlpha 为 false，可以通过着色器在采样时反转处理
// 由于 Ebiten 不允许在游戏启动前 ReadPixels，我们保持纹理原始格式
func LoadPremultipliedTexture(path string) (*ebiten.Image, error) {
	img, _, err := ebitenutil.NewImageFromFile(path)
	if err != nil {
		return nil, err
	}
	return img, nil
}
