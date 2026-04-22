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

	// 遮罩管理
	drawableClippingManager  *ClippingManager
	offscreenClippingManager *ClippingManager
	maskTextures             []*ebiten.Image

	// 离屏管理
	offscreenManager  *OffscreenManager
	offscreenTextures map[int]*RenderTarget

	// 渲染状态
	mvpMatrix        *cubismmath.Matrix44
	sortedIndices    []int
	currentOffscreen *offscreen.Offscreen
	currentFBO       *ebiten.Image
	modelRootFBO     *ebiten.Image

	// 用于最终绘制的矩形区域
	final image.Rectangle
}

// NewRenderer 创建一个新的渲染器
func NewRenderer(model *cubism.Model) (r *Renderer, err error) {
	modelPtr := model.GetMoc().ModelPtr
	core := model.GetCore()
	size, _, _ := core.GetCanvasInfo(modelPtr)

	// 加载纹理
	m := make(map[string]*ebiten.Image)
	ts := model.GetTextures()
	for _, t := range ts {
		img, _, err := ebitenutil.NewImageFromFile(t)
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

	r = &Renderer{
		fb:                ebiten.NewImage(int(size.X), int(size.Y)),
		mb:                ebiten.NewImage(int(size.X), int(size.Y)),
		surface:           ebiten.NewImage(int(size.X), int(size.Y)),
		textureMap:        m,
		model:             model,
		shader:            shader,
		mvpMatrix:         cubismmath.NewMatrix44(),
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
	r.maskTextures = make([]*ebiten.Image, maskBufferCount)
	for i := 0; i < maskBufferCount; i++ {
		r.maskTextures[i] = ebiten.NewImage(maskSize, maskSize)
	}

	r.offscreenClippingManager = NewClippingManager()
	r.offscreenClippingManager.Initialize(model.GetCubismUserModel(), maskBufferCount, ObjectTypeOffscreen)

	// 初始化离屏管理器
	r.offscreenManager = NewOffscreenManager()

	// 缓存模型数据
	r.drawables = model.GetDrawables()
	r.offscreens = model.GetOffscreens()
	r.sortedIndices = model.GetSortedIndices()

	return r, nil
}

// Update 更新渲染器状态（每帧调用）
func (r *Renderer) Update() error {
	r.model.Update(1.0 / float64(ebiten.TPS()))
	r.drawables = r.model.GetDrawables()
	r.offscreens = r.model.GetOffscreens()
	r.sortedIndices = r.model.GetSortedIndices()

	// 重建顶点缓存（简单实现，后续可优化为增量更新）
	vertices := make([][]ebiten.Vertex, len(r.drawables))
	for i, d := range r.drawables {
		v := make([]ebiten.Vertex, len(d.VertexPositions))
		for j := range d.VertexPositions {
			// 将模型坐标 [-1,1] 映射到像素坐标，同时应用 MVP 矩阵（此处为单位矩阵）
			x := (d.VertexPositions[j].X + 1) * float32(r.surface.Bounds().Dx()) / 2
			y := (d.VertexPositions[j].Y*-1 + 1) * float32(r.surface.Bounds().Dy()) / 2
			u := d.VertexUvs[j].X * float32(r.textureMap[d.Texture].Bounds().Dx())
			// 注意：Ebitengine 纹理坐标原点为左上，与 Live2D 一致，故不翻转 V
			vVal := d.VertexUvs[j].Y * float32(r.textureMap[d.Texture].Bounds().Dy())
			v[j] = ebiten.Vertex{
				DstX:   x,
				DstY:   y,
				SrcX:   u,
				SrcY:   vVal,
				ColorR: 1,
				ColorG: 1,
				ColorB: 1,
				ColorA: 1,
			}
		}
		vertices[i] = v
	}
	r.vertices = vertices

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
	lastOptions.ColorScale.SetA(r.model.GetOpacity())

	if opt.hidden {
		return
	}

	// 清空画布
	r.surface.Fill(opt.background)
	r.modelRootFBO = screen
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

	flags := r.drawableClippingManager.GetClearedMaskFlags()
	if !flags[ctx.BufferIndex] {
		maskTex.Clear()
		flags[ctx.BufferIndex] = true
	}

	for _, maskIdx := range ctx.ClippingIdList {
		maskDrawable := r.drawables[maskIdx]
		if !maskDrawable.DynamicFlag.IsVisible {
			continue
		}
		r.renderMaskShape(int(maskIdx), ctx)
	}
	r.currentFBO = prevFBO
}

// renderDrawableMesh 绘制 Drawable 网格
func (r *Renderer) renderDrawableMesh(index int, clipCtx *ClippingContext) {
	d := r.drawables[index]
	tex := r.textureMap[d.Texture]
	verts := r.vertices[index]

	op := &ebiten.DrawTrianglesShaderOptions{}
	op.Images[0] = tex

	uniforms := map[string]interface{}{
		"U_baseColor":     []float32{1, 1, 1, d.Opacity},
		"U_multiplyColor": d.MultiplyColor[:],
		"U_screenColor":   d.ScreenColor[:],
		"U_hasMask":       float32(0),
		"U_invertMask":    float32(0),
		"U_channelFlag":   []float32{0, 0, 0, 0},
		// 矩阵 Uniform 也要设置默认值（即使不用遮罩也要传，避免未定义行为）
		"G0": []float32{1, 0, 0, 0},
		"G1": []float32{0, 1, 0, 0},
		"G2": []float32{0, 0, 1, 0},
		"G3": []float32{0, 0, 0, 1},
	}
	if clipCtx != nil {
		op.Images[1] = r.getDrawableMaskBuffer(clipCtx.BufferIndex)
		uniforms["U_hasMask"] = 1
		uniforms["U_invertMask"] = boolToInt(d.ConstantFlag.IsInvertedMask)
		uniforms["U_channelFlag"] = []float32{
			r.drawableClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).R,
			r.drawableClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).G,
			r.drawableClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).B,
			r.drawableClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).A,
		}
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
func (r *Renderer) renderMaskShape(index int, ctx *ClippingContext) {
	d := r.drawables[index]
	tex := r.textureMap[d.Texture]
	verts := r.vertices[index]

	op := &ebiten.DrawTrianglesShaderOptions{}
	op.Images[0] = tex
	op.Uniforms = map[string]interface{}{
		"U_channelFlag": []float32{
			r.drawableClippingManager.GetChannelFlagAsColor(ctx.LayoutChannelIndex).R,
			r.drawableClippingManager.GetChannelFlagAsColor(ctx.LayoutChannelIndex).G,
			r.drawableClippingManager.GetChannelFlagAsColor(ctx.LayoutChannelIndex).B,
			r.drawableClippingManager.GetChannelFlagAsColor(ctx.LayoutChannelIndex).A,
		},
	}
	// 传递遮罩矩阵的四列
	op.Uniforms["G0"] = ctx.MatrixForMask.Col(0)
	op.Uniforms["G1"] = ctx.MatrixForMask.Col(1)
	op.Uniforms["G2"] = ctx.MatrixForMask.Col(2)
	op.Uniforms["G3"] = ctx.MatrixForMask.Col(3)
	r.currentFBO.DrawTrianglesShader(verts, d.VertexIndices, r.shader, op)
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
func (r *Renderer) submitDrawToParentOffscreen(childIndex int, childType int) {
	if r.currentOffscreen == nil || r.currentOffscreen.Index == childIndex {
		return
	}
	currentOwner := r.currentOffscreen.OwnerPartIndex
	var targetParent int32 = -1
	switch childType {
	case ObjectTypeDrawable:
		targetParent = r.model.GetCore().GetDrawableParentPartIndex(r.model.GetMoc().ModelPtr, int32(childIndex))
	case ObjectTypeOffscreen:
		targetParent = r.model.GetCore().GetPartParentPartIndex(r.model.GetMoc().ModelPtr, r.offscreens[childIndex].OwnerPartIndex)
	}
	p := targetParent
	for p != -1 {
		if p == currentOwner {
			return
		}
		p = r.model.GetCore().GetPartParentPartIndex(r.model.GetMoc().ModelPtr, p)
	}
	r.drawOffscreen(r.currentOffscreen)
	r.submitDrawToParentOffscreen(childIndex, childType)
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

	prevOffscreen := r.currentOffscreen
	prevFBO := r.currentFBO
	oldTarget := rt.OldTarget
	if oldTarget != nil {
		r.currentFBO = oldTarget.Image
	}
	r.currentOffscreen = offscreen.ParentOffscreen

	r.renderOffscreenMesh(offscreen, clipCtx)

	r.currentOffscreen = prevOffscreen
	r.currentFBO = prevFBO
}

// renderMaskForOffscreen 为离屏绘制遮罩形状
func (r *Renderer) renderMaskForOffscreen(ctx *ClippingContext) {
	maskTex := r.getOffscreenMaskBuffer(ctx.BufferIndex)
	if maskTex == nil {
		return
	}
	prevFBO := r.currentFBO
	r.currentFBO = maskTex

	flags := r.offscreenClippingManager.GetClearedMaskFlags()
	if !flags[ctx.BufferIndex] {
		maskTex.Clear()
		flags[ctx.BufferIndex] = true
	}
	for _, maskIdx := range ctx.ClippingIdList {
		d := r.drawables[maskIdx]
		if !d.DynamicFlag.IsVisible {
			continue
		}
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
	verts := []ebiten.Vertex{
		{DstX: 0, DstY: 0, SrcX: 0, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1},
		{DstX: w, DstY: 0, SrcX: w, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1},
		{DstX: 0, DstY: h, SrcX: 0, SrcY: h, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1},
		{DstX: w, DstY: h, SrcX: w, SrcY: h, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1},
	}
	indices := []uint16{0, 1, 2, 2, 1, 3}

	op := &ebiten.DrawTrianglesShaderOptions{}
	op.Images[0] = rt.Image

	uniforms := map[string]interface{}{
		"U_baseColor":     []float32{1, 1, 1, offscreen.Opacity},
		"U_multiplyColor": offscreen.MultiplyColor[:],
		"U_screenColor":   offscreen.ScreenColor[:],
	}
	if clipCtx != nil {
		op.Images[1] = r.getOffscreenMaskBuffer(clipCtx.BufferIndex)
		uniforms["U_hasMask"] = 1
		uniforms["U_invertMask"] = boolToInt(offscreen.InvertedMask)
		uniforms["U_channelFlag"] = []float32{
			r.offscreenClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).R,
			r.offscreenClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).G,
			r.offscreenClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).B,
			r.offscreenClippingManager.GetChannelFlagAsColor(clipCtx.LayoutChannelIndex).A,
		}
		// 传递遮罩矩阵的四列
		uniforms["G0"] = clipCtx.MatrixForMask.Col(0)
		uniforms["G1"] = clipCtx.MatrixForMask.Col(1)
		uniforms["G2"] = clipCtx.MatrixForMask.Col(2)
		uniforms["G3"] = clipCtx.MatrixForMask.Col(3)
	} else {
		uniforms["U_hasMask"] = 0
	}
	colorBlend := offscreen.BlendMode & 0xFF
	alphaBlend := (offscreen.BlendMode >> 8) & 0xFF
	blendModeEncoded := (colorBlend << 16) | alphaBlend
	uniforms["U_blendMode"] = float32(blendModeEncoded)

	op.Uniforms = uniforms
	op.Blend = ebiten.BlendSourceOver

	target := r.currentFBO
	if target == nil {
		target = r.surface
	}
	target.DrawTrianglesShader(verts, indices, r.shader, op)
}

// ========== 辅助方法 ==========

func (r *Renderer) getDrawableMaskBuffer(index int) *ebiten.Image {
	if index >= 0 && index < len(r.maskTextures) {
		return r.maskTextures[index]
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
