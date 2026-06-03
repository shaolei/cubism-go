package renderer

import (
	_ "embed"
	"image"
	"image/color"
	_ "image/png"

	"sort"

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

// MaxRenderTargetSize limits the longest edge of internal render targets.
// Cubism 5.3 PRO models can have very large canvases and many offscreens; using
// the raw moc canvas size for every Ebiten Image can create multi-GB targets.
// Set to 0 to disable the limit.
var MaxRenderTargetSize = 2048

// MaxMaskBufferSize limits per-context mask images. Set to 0 to disable.
// The default keeps the original texture-sized masks to preserve fine clipping
// details around eyes and eyelids.
var MaxMaskBufferSize = 0

var whiteTex1x1 *ebiten.Image

func getWhiteTex() *ebiten.Image {
	if whiteTex1x1 == nil {
		whiteTex1x1 = ebiten.NewImage(1, 1)
		whiteTex1x1.Fill(color.RGBA{255, 255, 255, 255})
	}
	return whiteTex1x1
}

func limitedRenderTargetSize(width, height int) (int, int) {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	if MaxRenderTargetSize <= 0 {
		return width, height
	}
	longest := width
	if height > longest {
		longest = height
	}
	if longest <= MaxRenderTargetSize {
		return width, height
	}
	scale := float64(MaxRenderTargetSize) / float64(longest)
	w := int(float64(width)*scale + 0.5)
	h := int(float64(height)*scale + 0.5)
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

//go:embed shader.kage
var shaderSrc []byte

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
	shader *ebiten.Shader

	drawableClippingManager  *ClippingManager
	offscreenClippingManager *ClippingManager

	// 离屏管理
	offscreenManager  *OffscreenManager
	offscreenTextures map[int]*RenderTarget

	// 渲染状态
	modelOpacity     float32 // cached from model
	DebugMode        float32 // 0=normal, 1=showClipCoord, 2=showAlpha
	mvpMatrix        *cubismmath.Matrix44
	sortedIndices    []int
	currentOffscreen *offscreen.Offscreen
	currentFBO       *ebiten.Image
	modelRootFBO     *ebiten.Image
	blendSource      *ebiten.Image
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

	renderW, renderH := limitedRenderTargetSize(int(size.X), int(size.Y))
	r = &Renderer{
		fb:                ebiten.NewImage(renderW, renderH),
		mb:                ebiten.NewImage(renderW, renderH),
		surface:           ebiten.NewImage(renderW, renderH),
		textureMap:        m,
		model:             model,
		shader:            shader,
		mvpMatrix:         cubismmath.NewMatrix44(),
		ppu:               ppu,
		offscreenTextures: make(map[int]*RenderTarget),
	}

	// 初始化遮罩管理器
	maskBufferCount := 1
	if model.GetVersion() >= 40 {
		maskBufferCount = 2
	}
	maskBufferSize := DefaultMaskBufferSize
	for _, img := range m {
		if img != nil {
			maskBufferSize = img.Bounds().Dx()
			break
		}
	}
	if MaxMaskBufferSize > 0 && maskBufferSize > MaxMaskBufferSize {
		maskBufferSize = MaxMaskBufferSize
	}

	r.drawableClippingManager = NewClippingManager()
	r.drawableClippingManager.SetMaskBufferSize(maskBufferSize)
	r.drawableClippingManager.Initialize(model.GetCubismUserModel(), maskBufferCount, ObjectTypeDrawable)
	r.offscreenClippingManager = NewClippingManager()
	r.offscreenClippingManager.SetMaskBufferSize(maskBufferSize)
	r.offscreenClippingManager.Initialize(model.GetCubismUserModel(), maskBufferCount, ObjectTypeOffscreen)

	// 初始化离屏管理器
	r.offscreenManager = NewOffscreenManager()

	// 缓存模型数据
	r.drawables = model.GetDrawables()
	r.offscreens = model.GetOffscreens()
	r.sortedIndices = model.GetSortedIndices()

	// 初始化高精度遮罩计算（首次加载时调用一次）
	// Ebiten 使用 OpenGL 后端，对应官方 OpenGL 渲染器，isRightHanded 传 false
	r.drawableClippingManager.SetupMatrixForHighPrecision(model.GetCubismModel(), model.GetDrawables(), false, ObjectTypeDrawable, nil, ppu)
	r.offscreenClippingManager.SetupMatrixForHighPrecision(model.GetCubismModel(), model.GetDrawables(), false, ObjectTypeOffscreen, r.mvpMatrix, ppu)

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
		// Stable sort: renderOrder primary, original index tie-break.
		// Must NOT reorder by texture/blend/mask within same order —
		// Live2D artist-defined layering depends on drawable index order.
		sort.SliceStable(entries, func(i, j int) bool {
			a, b := entries[i], entries[j]
			if a.order != b.order {
				return a.order < b.order
			}
			return a.index < b.index
		})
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

	// Per-mask dirty tracking: vertex change marks all contexts dirty
	vertexPositionsDidChange := false
	for i := range r.drawables {
		if dynamicFlags[i].VertexPositionsDidChange {
			vertexPositionsDidChange = true
			break
		}
	}
	if vertexPositionsDidChange {
		r.drawableClippingManager.MarkAllDirty()
		r.offscreenClippingManager.MarkAllDirty()
	}
	if len(r.drawableClippingManager.GetClippingContextListForMask()) > 0 {
		r.drawableClippingManager.SetupMatrixForHighPrecision(r.model.GetCubismModel(), r.drawables, false, ObjectTypeDrawable, nil, r.ppu)
	}
	if len(r.offscreenClippingManager.GetClippingContextListForMask()) > 0 {
		r.offscreenClippingManager.SetupMatrixForHighPrecision(r.model.GetCubismModel(), r.drawables, false, ObjectTypeOffscreen, r.mvpMatrix, r.ppu)
	}

	// Build mask shapes before the main pass so later shader draws can sample them.
	r.drawableClippingManager.BuildDirtyMasks(r.drawables, r.textureMap)
	r.offscreenClippingManager.BuildDirtyMasks(r.drawables, r.textureMap)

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
					DstX: x,
					DstY: y,
					SrcX: u,
					SrcY: vVal,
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

	r.modelOpacity = r.model.GetOpacity()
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
	lastOptions.ColorScale.SetA(r.modelOpacity)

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

	// 方案A：遮罩裁剪在 shader 中通过 step() 直接完成，不需要渲染遮罩纹理

	// 绘制 Drawable 本身
	r.renderDrawableMesh(index, clipCtx)
}

// renderDrawableMesh 绘制 Drawable 网格
func (r *Renderer) renderDrawableMesh(index int, clipCtx *ClippingContext) {
	d := r.drawables[index]
	tex := r.textureMap[d.Texture]
	verts := r.vertices[index]
	colorBlend := d.BlendMode & 0xFF
	alphaBlend := (d.BlendMode >> 8) & 0xFF
	blendModeEncoded := (colorBlend << 16) | alphaBlend

	// 方案A：在 CPU 端用 MatrixForDraw 计算遮罩 UV 坐标，存入 Custom0/Custom1
	// MatrixForDraw 输出 UV [0,1]，shader 内用 step() 检测边界
	if (clipCtx != nil && clipCtx.IsUsing) || blendModeEncoded != 0 {
		var drawMat *cubismmath.Matrix44
		var maskSize float32
		if clipCtx != nil && clipCtx.IsUsing {
			drawMat = clipCtx.MatrixForDraw
			maskSize = float32(r.drawableClippingManager.GetMaskBufferSize())
		}
		newVerts := make([]ebiten.Vertex, len(verts))
		copy(newVerts, verts)
		for j := range newVerts {
			if drawMat != nil {
				p := d.VertexPositions[j]
				uvX := drawMat.Tr[0]*p.X + drawMat.Tr[4]*p.Y + drawMat.Tr[12]
				uvY := drawMat.Tr[1]*p.X + drawMat.Tr[5]*p.Y + drawMat.Tr[13]
				newVerts[j].Custom0 = uvX * maskSize
				newVerts[j].Custom1 = uvY * maskSize
			}
			if blendModeEncoded != 0 {
				newVerts[j].Custom2 = newVerts[j].DstX
				newVerts[j].Custom3 = newVerts[j].DstY
			}
		}
		verts = newVerts
	}

	op := &ebiten.DrawTrianglesShaderOptions{}
	op.Images[0] = tex

	// MVP 矩阵和尺寸信息（用于着色器坐标转换和将来的顶点变换优化）
	surfaceW := float32(r.surface.Bounds().Dx())
	surfaceH := float32(r.surface.Bounds().Dy())

	uniforms := map[string]interface{}{
		"U_baseColor":     []float32{d.Opacity, d.Opacity, d.Opacity, d.Opacity},
		"U_multiplyColor": d.MultiplyColor[:],
		"U_screenColor":   d.ScreenColor[:],
		"U_hasMask":       float32(0),
		"U_invertMask":    float32(0),
		// MVP 矩阵（仅用于混合模式坐标计算）
		"MVP0":         r.mvpMatrix.Col(0),
		"MVP1":         r.mvpMatrix.Col(1),
		"MVP2":         r.mvpMatrix.Col(2),
		"MVP3":         r.mvpMatrix.Col(3),
		"USurfaceSize": []float32{surfaceW, surfaceH},
		// 矩阵 Uniform 也要设置默认值（即使不用遮罩也要传，避免未定义行为）
	}
	if clipCtx != nil && clipCtx.IsUsing {
		uniforms["U_hasMask"] = float32(1)
		uniforms["U_invertMask"] = float32(boolToInt(d.ConstantFlag.IsInvertedMask))
		if mask := r.drawableClippingManager.GetMaskImage(clipCtx); mask != nil {
			op.Images[1] = mask
		}
	}
	uniforms["U_blendMode"] = float32(blendModeEncoded)
	uniforms["U_debug"] = r.DebugMode

	op.Uniforms = uniforms
	op.Blend = ebiten.BlendSourceOver

	target := r.currentFBO
	if target == nil {
		target = r.surface
	}
	if blendModeEncoded != 0 {
		op.Images[2] = r.captureBlendSource(target)
	}
	target.DrawTrianglesShader(verts, d.VertexIndices, r.shader, op)
}

// renderMaskShape 绘制单个遮罩形状
// 使用 DrawTriangles（立即可读）+ 纯白 1x1 纹理渲染遮罩形状到遮罩纹理
// 遮罩纹理使用 alpha 通道：alpha=1 遮罩内，alpha=0 遮罩外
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

	var oldFBO *ebiten.Image
	if offscreen.ParentOffscreen != nil {
		if oldRT := r.offscreenTextures[offscreen.ParentOffscreen.Index]; oldRT != nil {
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

	oldTarget := rt.OldTarget
	if oldTarget != nil {
		r.currentFBO = oldTarget.Image
	} else {
		r.currentFBO = r.surface
	}
	r.currentOffscreen = offscreen.ParentOffscreen

	r.renderOffscreenMesh(offscreen, clipCtx)
}

// renderOffscreenMesh 将离屏纹理绘制到父目标
func (r *Renderer) renderOffscreenMesh(offscreen *offscreen.Offscreen, clipCtx *ClippingContext) {
	rt := r.offscreenTextures[offscreen.Index]
	if rt == nil {
		return
	}
	w, h := float32(rt.Width), float32(rt.Height)
	colorBlend := offscreen.BlendMode & 0xFF
	alphaBlend := (offscreen.BlendMode >> 8) & 0xFF
	blendModeEncoded := (colorBlend << 16) | alphaBlend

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

	if blendModeEncoded != 0 {
		for j := range verts {
			verts[j].Custom2 = verts[j].DstX
			verts[j].Custom3 = verts[j].DstY
		}
	}

	// 方案A：CPU 端用 MatrixForDraw（含 invMvp）从 NDC 计算遮罩 UV
	if clipCtx != nil && clipCtx.IsUsing {
		drawMat := clipCtx.MatrixForDraw
		maskSize := float32(r.offscreenClippingManager.GetMaskBufferSize())
		for j := range verts {
			ndcX, ndcY := verts[j].ColorR, verts[j].ColorG
			uvX := drawMat.Tr[0]*ndcX + drawMat.Tr[4]*ndcY + drawMat.Tr[12]
			uvY := drawMat.Tr[1]*ndcX + drawMat.Tr[5]*ndcY + drawMat.Tr[13]
			verts[j].Custom0 = uvX * maskSize
			verts[j].Custom1 = uvY * maskSize
		}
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
		"U_baseColor":     []float32{offscreen.Opacity, offscreen.Opacity, offscreen.Opacity, offscreen.Opacity},
		"U_multiplyColor": offscreen.MultiplyColor[:],
		"U_screenColor":   offscreen.ScreenColor[:],
		"U_hasMask":       float32(0),
		"U_invertMask":    float32(0),
		"MVP0":            r.mvpMatrix.Col(0),
		"MVP1":            r.mvpMatrix.Col(1),
		"MVP2":            r.mvpMatrix.Col(2),
		"MVP3":            r.mvpMatrix.Col(3),
		"USurfaceSize":    []float32{targetW, targetH},
	}
	if clipCtx != nil && clipCtx.IsUsing {
		uniforms["U_hasMask"] = float32(1)
		uniforms["U_invertMask"] = float32(boolToInt(offscreen.IsInvertedMask()))
		if mask := r.offscreenClippingManager.GetMaskImage(clipCtx); mask != nil {
			op.Images[1] = mask
		}
	}
	uniforms["U_blendMode"] = float32(blendModeEncoded)
	uniforms["U_debug"] = r.DebugMode

	if blendModeEncoded != 0 {
		op.Images[2] = r.captureBlendSource(target)
	}

	op.Uniforms = uniforms
	op.Blend = ebiten.BlendSourceOver

	target.DrawTrianglesShader(verts, indices, r.shader, op)
}

// ========== 辅助方法 ==========

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (r *Renderer) captureBlendSource(target *ebiten.Image) *ebiten.Image {
	if target == nil {
		return nil
	}
	b := target.Bounds()
	w, h := b.Dx(), b.Dy()
	if r.blendSource == nil || r.blendSource.Bounds().Dx() != w || r.blendSource.Bounds().Dy() != h {
		if r.blendSource != nil {
			r.blendSource.Dispose()
		}
		r.blendSource = ebiten.NewImage(w, h)
	}
	r.blendSource.Clear()
	r.blendSource.DrawImage(target, nil)
	return r.blendSource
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

// Close releases all GPU resources held by the Renderer.
func (r *Renderer) Close() {
	if r.shader != nil {
		r.shader.Dispose()
	}
	if r.fb != nil {
		r.fb.Dispose()
	}
	if r.mb != nil {
		r.mb.Dispose()
	}
	if r.surface != nil {
		r.surface.Dispose()
	}
	if r.blendSource != nil {
		r.blendSource.Dispose()
	}
	for _, img := range r.textureMap {
		img.Dispose()
	}
	for _, rt := range r.offscreenTextures {
		if rt.Image != nil {
			rt.Image.Dispose()
		}
	}
	if r.drawableClippingManager != nil {
		r.drawableClippingManager.Close()
	}
	if r.offscreenClippingManager != nil {
		r.offscreenClippingManager.Close()
	}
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
