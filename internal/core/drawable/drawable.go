package drawable

type Drawable struct {
	Id              string
	Texture         int32
	VertexPositions []Vector2
	VertexUvs       []Vector2
	VertexIndices   []uint16
	ConstantFlag    ConstantFlag
	DynamicFlag     DynamicFlag
	Opacity         float32
	Masks           []int32

	// 新增：渲染用数据
	BlendMode     int32      // 混合模式 (颜色混合类型)
	MultiplyColor [4]float32 // RGBA
	ScreenColor   [4]float32 // RGBA
}
