package renderer

import (
	cubismmath "github.com/shaolei/cubism-go/internal/math"
)

// ClippingContext 表示一个独立的遮罩组上下文
type ClippingContext struct {
	// 遮罩组成
	ClippingIdList  []int32 // 构成遮罩的 Drawable 索引列表
	ClippingIdCount int     // 遮罩数量

	// 使用状态
	IsUsing bool // 当前帧是否需要使用此遮罩
	Dirty   bool // 本帧是否需要重算矩阵（顶点/包围盒变化时置位）

	// 纹理布局
	LayoutChannelIndex int               // 分配到的通道索引 (0:R, 1:G, 2:B, 3:A)
	LayoutBounds       *cubismmath.RectF // 在当前纹理通道中占用的 UV 区域
	BufferIndex        int               // 使用的遮罩纹理索引 (0 ~ renderTextureCount-1)

	// 包围盒
	AllClippedDrawRect *cubismmath.RectF // 所有被此遮罩裁剪的 Drawable 在模型坐标下的总包围盒

	// 变换矩阵
	MatrixForMask *cubismmath.Matrix44 // 用于绘制遮罩形状的矩阵
	MatrixForDraw *cubismmath.Matrix44 // 用于采样遮罩纹理的矩阵

	// 被裁剪对象列表
	ClippedDrawableList  []int32 // 被此遮罩裁剪的 Drawable 索引
	ClippedOffscreenList []int32 // 被此遮罩裁剪的 Offscreen 索引

	// 所属管理器
	owner *ClippingManager
}

// NewClippingContext 创建一个新的遮罩上下文
func NewClippingContext(owner *ClippingManager, clippingIds []int32) *ClippingContext {
	ctx := &ClippingContext{
		ClippingIdList:       clippingIds,
		ClippingIdCount:      len(clippingIds),
		IsUsing:              false,
		LayoutChannelIndex:   0,
		LayoutBounds:         cubismmath.NewRectF(0, 0, 0, 0),
		BufferIndex:          0,
		AllClippedDrawRect:   cubismmath.NewRectF(0, 0, 0, 0),
		MatrixForMask:        cubismmath.NewMatrix44(),
		MatrixForDraw:        cubismmath.NewMatrix44(),
		ClippedDrawableList:  make([]int32, 0),
		ClippedOffscreenList: make([]int32, 0),
		owner:                owner,
	}
	return ctx
}

// GetClippingManager 返回所属的管理器
func (c *ClippingContext) GetClippingManager() *ClippingManager {
	return c.owner
}

// AddClippedDrawable 添加被裁剪的 Drawable
func (c *ClippingContext) AddClippedDrawable(index int32) {
	c.ClippedDrawableList = append(c.ClippedDrawableList, index)
}

// AddClippedOffscreen 添加被裁剪的 Offscreen
func (c *ClippingContext) AddClippedOffscreen(index int32) {
	c.ClippedOffscreenList = append(c.ClippedOffscreenList, index)
}
