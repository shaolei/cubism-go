package cubismmath

// RectF 表示一个浮点矩形，与官方 csmRectF 对应
type RectF struct {
	X, Y, Width, Height float32
}

// NewRectF 创建一个新的矩形
func NewRectF(x, y, w, h float32) *RectF {
	return &RectF{X: x, Y: y, Width: w, Height: h}
}

// SetRect 设置矩形边界
func (r *RectF) SetRect(other *RectF) {
	r.X = other.X
	r.Y = other.Y
	r.Width = other.Width
	r.Height = other.Height
}

// GetRight 返回右边界 (X + Width)
func (r *RectF) GetRight() float32 {
	return r.X + r.Width
}

// GetBottom 返回底边界 (Y + Height)
func (r *RectF) GetBottom() float32 {
	return r.Y + r.Height
}

// Expand 扩展矩形 (对称扩展)
func (r *RectF) Expand(w, h float32) {
	r.X -= w
	r.Y -= h
	r.Width += w * 2.0
	r.Height += h * 2.0
}
