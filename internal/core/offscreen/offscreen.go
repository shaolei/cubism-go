package offscreen

// Offscreen 离屏渲染对象数据
type Offscreen struct {
	Index          int     // 自身的索引
	OwnerPartIndex int32   // 所属 Part 索引
	Masks          []int32 // 遮罩 Drawable 索引
	BlendMode      int32   // 混合模式
	MultiplyColor  [4]float32
	ScreenColor    [4]float32
	Opacity        float32
	Culling        bool  // 是否进行背面剔除
	InvertedMask   bool  // 遮罩是否反相
	ConstantFlag   uint8 // 常量标志 (csmFlags)
	// 运行时渲染目标 (在渲染器中设置)
	RenderTarget interface{}

	// 用于嵌套关系
	ParentOffscreen *Offscreen
}

// 解析 ConstantFlag (与 Drawable 类似)
func (o *Offscreen) IsCulling() bool {
	return o.ConstantFlag&0x04 != 0 // csmIsDoubleSided 的反义？Offscreen 的 culling 标志可能不同，需验证
}

func (o *Offscreen) IsInvertedMask() bool {
	return o.ConstantFlag&0x08 != 0
}

// GetParentPartOffscreen 返回父级 Offscreen（需在构建时设置）
func (o *Offscreen) GetParentPartOffscreen() *Offscreen {
	return o.ParentOffscreen
}
