package drawable

// 颜色混合模式 (与 csmColorBlendType 一致)
const (
	ColorBlendTypeNormal      = 0
	ColorBlendTypeAdd         = 3
	ColorBlendTypeAddGlow     = 4
	ColorBlendTypeDarken      = 5
	ColorBlendTypeMultiply    = 6
	ColorBlendTypeColorBurn   = 7
	ColorBlendTypeLinearBurn  = 8
	ColorBlendTypeLighten     = 9
	ColorBlendTypeScreen      = 10
	ColorBlendTypeColorDodge  = 11
	ColorBlendTypeOverlay     = 12
	ColorBlendTypeSoftLight   = 13
	ColorBlendTypeHardLight   = 14
	ColorBlendTypeLinearLight = 15
	ColorBlendTypeHue         = 16
	ColorBlendTypeColor       = 17
	// 兼容旧版
	ColorBlendTypeAddCompatible      = 1
	ColorBlendTypeMultiplyCompatible = 2
)

// Alpha 混合模式
const (
	AlphaBlendTypeOver         = 0
	AlphaBlendTypeAtop         = 1
	AlphaBlendTypeOut          = 2
	AlphaBlendTypeConjointOver = 3
	AlphaBlendTypeDisjointOver = 4
)
