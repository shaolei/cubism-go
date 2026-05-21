package cubism

import "github.com/shaolei/cubism-go/internal/core/drawable"

type Drawable struct {
	Id              string
	Texture         string
	VertexPositions []drawable.Vector2
	VertexUvs       []drawable.Vector2
	VertexIndices   []uint16
	ConstantFlag    drawable.ConstantFlag
	DynamicFlag     drawable.DynamicFlag
	Opacity         float32
	Masks           []int32
	// 新增：渲染用数据
	BlendMode     int32      // 混合模式 (颜色混合类型)
	MultiplyColor [4]float32 // RGBA
	ScreenColor   [4]float32 // RGBA
}
