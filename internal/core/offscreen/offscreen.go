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
// 注意：ConstantFlag 的 bit 布局：
//   bit 0 (0x01): BlendAdditive
//   bit 1 (0x02): BlendMultiplicative
//   bit 2 (0x04): IsDoubleSided (双面渲染)
//   bit 3 (0x08): IsInvertedMask
//
// IsCulling 逻辑：
//   - IsDoubleSided = true (bit 2 = 1): 双面渲染，culling = false
//   - IsDoubleSided = false (bit 2 = 0): 单面渲染，culling = true
func (o *Offscreen) IsCulling() bool {
	return (o.ConstantFlag & 0x04) == 0 // IsDoubleSided=false 时启用 culling
}

// IsInvertedMask 返回遮罩是否反相
// bit 3 (0x08): IsInvertedMask
func (o *Offscreen) IsInvertedMask() bool {
	return (o.ConstantFlag & 0x08) != 0
}

// GetParentPartOffscreen 返回父级 Offscreen（需在构建时设置）
func (o *Offscreen) GetParentPartOffscreen() *Offscreen {
	return o.ParentOffscreen
}
