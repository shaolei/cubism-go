package core

import (
	"fmt"
	"strconv"
	"strings"

	core_5_0_0 "github.com/shaolei/cubism-go/internal/core/core_5_0_0"
	core_6_0_1 "github.com/shaolei/cubism-go/internal/core/core_6_0_1"
	"github.com/shaolei/cubism-go/internal/core/drawable"
	"github.com/shaolei/cubism-go/internal/core/minimum"
	"github.com/shaolei/cubism-go/internal/core/moc"
	"github.com/shaolei/cubism-go/internal/core/parameter"
)

type Core interface {
	LoadMoc(path string) (moc.Moc, error)
	GetVersion() string
	GetDynamicFlags(uintptr) []drawable.DynamicFlag
	ResetDrawableDynamicFlags(uintptr)
	GetOpacities(uintptr) []float32
	GetVertexPositions(uintptr) [][]drawable.Vector2
	GetDrawables(uintptr) []drawable.Drawable
	GetParameters(uintptr) []parameter.Parameter
	GetParameterIds(uintptr) []string
	GetParameterValue(uintptr, string) float32
	SetParameterValue(uintptr, string, float32)
	GetParameterValueByIndex(uintptr, int) float32
	SetParameterValueByIndex(uintptr, int, float32)
	GetParameterCount(uintptr) int
	GetParameterValues(uintptr) []float32
	GetParameterMinimumValues(uintptr) []float32
	GetParameterMaximumValues(uintptr) []float32
	GetParameterDefaultValues(uintptr) []float32
	GetPartIds(uintptr) []string
	GetPartOpacities(uintptr) []float32
	SetPartOpacity(uintptr, string, float32)
	SetPartOpacityByIndex(uintptr, int, float32)
	GetPartOpacityByIndex(uintptr, int) float32
	GetSortedDrawableIndices(uintptr) []int
	GetRenderOrders(uintptr) []int32
	GetCanvasInfo(uintptr) (drawable.Vector2, drawable.Vector2, float32)
	Update(uintptr)
	// 获取 Drawable 渲染数据数组
	GetDrawableBlendModes(modelPtr uintptr) []int32
	GetDrawableMultiplyColors(modelPtr uintptr) [][4]float32
	GetDrawableScreenColors(modelPtr uintptr) [][4]float32

	// Offscreen 相关
	GetOffscreenCount(modelPtr uintptr) int32
	GetOffscreenOwnerIndices(modelPtr uintptr) []int32
	GetOffscreenMaskCounts(modelPtr uintptr) []int32
	GetOffscreenMasksPtr(modelPtr uintptr) uintptr // 返回二级指针，用于 GetOffscreenMasksByIndex
	GetOffscreenBlendModes(modelPtr uintptr) []int32
	GetOffscreenMultiplyColors(modelPtr uintptr) [][4]float32
	GetOffscreenScreenColors(modelPtr uintptr) [][4]float32
	GetOffscreenOpacities(modelPtr uintptr) []float32
	GetOffscreenConstantFlags(modelPtr uintptr) []uint8
	// GetOffscreenMasksByIndex 从 const csmInt32** 中获取指定索引的遮罩数组
	GetOffscreenMasksByIndex(ptr uintptr, index int, count int) []int32

	// 获取 Drawable 的父 Part 索引数组
	GetDrawableParentPartIndices(modelPtr uintptr) []int32
	// 获取单个 Drawable 的父 Part 索引（便捷方法）
	GetDrawableParentPartIndex(modelPtr uintptr, drawableIndex int32) int32

	// 获取 Part 的父 Part 索引数组
	GetPartParentPartIndices(modelPtr uintptr) []int32
	// 获取单个 Part 的父 Part 索引（便捷方法）
	GetPartParentPartIndex(modelPtr uintptr, partIndex int32) int32
}

func NewCore(lib string) (c Core, err error) {
	l, err := openLibrary(lib)
	if err != nil {
		return
	}
	mc, err := minimum.NewCore(l)
	if err != nil {
		return
	}
	version := mc.GetVersion()

	// Parse major version to determine which core implementation to use
	major, err := parseMajorVersion(version)
	if err != nil {
		err = fmt.Errorf("failed to parse version %s: %w", version, err)
		return
	}

	switch major {
	case 5:
		c, err = core_5_0_0.NewCore(l)
	case 6:
		c, err = core_6_0_1.NewCore(l)
	default:
		err = fmt.Errorf("unsupported version: %s (major: %d)", version, major)
	}
	return
}

// parseMajorVersion extracts the major version number from a version string like "5.0.0" or "6.0.1"
func parseMajorVersion(version string) (int, error) {
	parts := strings.SplitN(version, ".", 2)
	if len(parts) == 0 {
		return 0, fmt.Errorf("invalid version format")
	}
	return strconv.Atoi(parts[0])
}
