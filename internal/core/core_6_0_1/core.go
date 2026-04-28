package core

import (
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/shaolei/cubism-go/internal/core/base"
	"github.com/shaolei/cubism-go/internal/core/drawable"
	"github.com/shaolei/cubism-go/internal/core/moc"
	"github.com/shaolei/cubism-go/internal/core/parameter"
	"github.com/shaolei/cubism-go/internal/utils"
)

// Core implements the Cubism Core API for version 6.x.
type Core struct {
	funcs base.Funcs
}

func NewCore(lib uintptr) (c *Core, err error) {
	c = new(Core)
	base.RegisterCommonFuncs(&c.funcs, lib)
	// v6 uses csmGetDrawableDrawOrders for sorting (v5 used csmGetDrawableRenderOrders)
	purego.RegisterLibFunc(&c.funcs.CsmGetDrawableSortOrders, lib, "csmGetDrawableDrawOrders")
	return
}

func (c *Core) LoadMoc(path string) (moc.Moc, error) {
	return base.LoadMoc(&c.funcs, path)
}

func (c *Core) GetVersion() string {
	return base.GetVersion(&c.funcs)
}

func (c *Core) GetDynamicFlags(modelPtr uintptr) []drawable.DynamicFlag {
	return base.GetDynamicFlags(&c.funcs, modelPtr)
}

func (c *Core) ResetDrawableDynamicFlags(modelPtr uintptr) {
	base.ResetDrawableDynamicFlags(&c.funcs, modelPtr)
}

func (c *Core) GetOpacities(modelPtr uintptr) []float32 {
	return base.GetOpacities(&c.funcs, modelPtr)
}

func (c *Core) GetVertexPositions(modelPtr uintptr) [][]drawable.Vector2 {
	return base.GetVertexPositions(&c.funcs, modelPtr)
}

func (c *Core) GetDrawables(modelPtr uintptr) []drawable.Drawable {
	return base.GetDrawables(&c.funcs, modelPtr)
}

func (c *Core) GetParameters(modelPtr uintptr) []parameter.Parameter {
	return base.GetParameters(&c.funcs, modelPtr)
}

func (c *Core) GetParameterIds(modelPtr uintptr) []string {
	return base.GetParameterIds(&c.funcs, modelPtr)
}

func (c *Core) GetParameterValue(modelPtr uintptr, id string) float32 {
	return base.GetParameterValue(&c.funcs, modelPtr, id)
}

func (c *Core) SetParameterValue(modelPtr uintptr, id string, value float32) {
	base.SetParameterValue(&c.funcs, modelPtr, id, value)
}

func (c *Core) GetParameterValueByIndex(modelPtr uintptr, index int) float32 {
	return base.GetParameterValueByIndex(&c.funcs, modelPtr, index)
}

func (c *Core) SetParameterValueByIndex(modelPtr uintptr, index int, value float32) {
	base.SetParameterValueByIndex(&c.funcs, modelPtr, index, value)
}

func (c *Core) GetPartIds(modelPtr uintptr) []string {
	return base.GetPartIds(&c.funcs, modelPtr)
}

func (c *Core) GetPartOpacities(modelPtr uintptr) []float32 {
	return base.GetPartOpacities(&c.funcs, modelPtr)
}

func (c *Core) SetPartOpacity(modelPtr uintptr, id string, value float32) {
	base.SetPartOpacity(&c.funcs, modelPtr, id, value)
}

func (c *Core) SetPartOpacityByIndex(modelPtr uintptr, index int, value float32) {
	base.SetPartOpacityByIndex(&c.funcs, modelPtr, index, value)
}

func (c *Core) GetPartOpacityByIndex(modelPtr uintptr, index int) float32 {
	return base.GetPartOpacityByIndex(&c.funcs, modelPtr, index)
}

func (c *Core) GetParameterCount(modelPtr uintptr) int {
	return base.GetParameterCount(&c.funcs, modelPtr)
}

func (c *Core) GetParameterValues(modelPtr uintptr) []float32 {
	return base.GetParameterValues(&c.funcs, modelPtr)
}

func (c *Core) GetParameterMinimumValues(modelPtr uintptr) []float32 {
	return base.GetParameterMinimumValues(&c.funcs, modelPtr)
}

func (c *Core) GetParameterMaximumValues(modelPtr uintptr) []float32 {
	return base.GetParameterMaximumValues(&c.funcs, modelPtr)
}

func (c *Core) GetParameterDefaultValues(modelPtr uintptr) []float32 {
	return base.GetParameterDefaultValues(&c.funcs, modelPtr)
}

func (c *Core) GetSortedDrawableIndices(modelPtr uintptr) []int {
	return base.GetSortedDrawableIndices(&c.funcs, modelPtr)
}

func (c *Core) GetRenderOrders(modelPtr uintptr) []int32 {
	return base.GetRenderOrders(&c.funcs, modelPtr)
}

func (c *Core) GetCanvasInfo(modelPtr uintptr) (drawable.Vector2, drawable.Vector2, float32) {
	return base.GetCanvasInfo(&c.funcs, modelPtr)
}

func (c *Core) Update(modelPtr uintptr) {
	base.Update(&c.funcs, modelPtr)
}

// ===== 新增: 混合模式相关 =====
func (c *Core) GetDrawableBlendModes(modelPtr uintptr) []int32 {
	return base.CsmGetDrawableBlendModes(&c.funcs, modelPtr)
}
func (c *Core) GetDrawableMultiplyColors(modelPtr uintptr) [][4]float32 {
	return base.CsmGetDrawableMultiplyColors(&c.funcs, modelPtr)
}
func (c *Core) GetDrawableScreenColors(modelPtr uintptr) [][4]float32 {
	return base.CsmGetDrawableScreenColors(&c.funcs, modelPtr)
}

// ===== 新增: Offscreen 相关 =====
func (c *Core) GetOffscreenCount(modelPtr uintptr) int32 {
	return base.CsmGetOffscreenCount(&c.funcs, modelPtr)
}
func (c *Core) GetOffscreenOwnerIndices(modelPtr uintptr) []int32 {
	return base.CsmGetOffscreenOwnerIndices(&c.funcs, modelPtr)
}
func (c *Core) GetOffscreenMaskCounts(modelPtr uintptr) []int32 {
	return base.CsmGetOffscreenMaskCounts(&c.funcs, modelPtr)
}
func (c *Core) GetOffscreenMasksPtr(modelPtr uintptr) uintptr {
	return base.CsmGetOffscreenMasksPtr(&c.funcs, modelPtr)
}
func (c *Core) GetOffscreenBlendModes(modelPtr uintptr) []int32 {
	return base.CsmGetOffscreenBlendModes(&c.funcs, modelPtr)
}
func (c *Core) GetOffscreenMultiplyColors(modelPtr uintptr) [][4]float32 {
	return base.CsmGetOffscreenMultiplyColors(&c.funcs, modelPtr)
}
func (c *Core) GetOffscreenScreenColors(modelPtr uintptr) [][4]float32 {
	return base.CsmGetOffscreenScreenColors(&c.funcs, modelPtr)
}
func (c *Core) GetOffscreenOpacities(modelPtr uintptr) []float32 {
	return base.CsmGetOffscreenOpacities(&c.funcs, modelPtr)
}
func (c *Core) GetOffscreenConstantFlags(modelPtr uintptr) []uint8 {
	return base.CsmGetOffscreenConstantFlags(&c.funcs, modelPtr)
}

// GetOffscreenMasksByIndex 从 const csmInt32** 中获取指定索引的遮罩数组
// ptr: csmGetOffscreenMasks 返回的二级指针
// index: offscreen 索引
// count: 该 offscreen 的遮罩数量
func (c *Core) GetOffscreenMasksByIndex(ptr uintptr, index int, count int) []int32 {
	if ptr == 0 || count <= 0 {
		return nil
	}
	// 二级指针解引用
	ptrToArray := *(*uintptr)(unsafe.Pointer(ptr + uintptr(index)*unsafe.Sizeof(uintptr(0))))
	return utils.Int32PtrToSlice(ptrToArray, count)
}

// GetDrawableParentPartIndices 返回所有 Drawable 的父 Part 索引数组
func (c *Core) GetDrawableParentPartIndices(modelPtr uintptr) []int32 {
	if c.funcs.CsmGetDrawableParentPartIndices == nil {
		return nil
	}
	ptr := c.funcs.CsmGetDrawableParentPartIndices(modelPtr)
	count := c.funcs.CsmGetDrawableCount(modelPtr)
	return utils.Int32PtrToSlice(ptr, int(count))
}

// GetDrawableParentPartIndex 返回指定 Drawable 的父 Part 索引
func (c *Core) GetDrawableParentPartIndex(modelPtr uintptr, drawableIndex int32) int32 {
	arr := c.GetDrawableParentPartIndices(modelPtr)
	if arr == nil || int(drawableIndex) >= len(arr) {
		return -1
	}
	return arr[drawableIndex]
}

// GetPartParentPartIndices 返回所有 Part 的父 Part 索引数组
func (c *Core) GetPartParentPartIndices(modelPtr uintptr) []int32 {
	if c.funcs.CsmGetPartParentPartIndices == nil {
		return nil
	}
	ptr := c.funcs.CsmGetPartParentPartIndices(modelPtr)
	count := c.funcs.CsmGetPartCount(modelPtr)
	return utils.Int32PtrToSlice(ptr, int(count))
}

// GetPartParentPartIndex 返回指定 Part 的父 Part 索引
func (c *Core) GetPartParentPartIndex(modelPtr uintptr, partIndex int32) int32 {
	arr := c.GetPartParentPartIndices(modelPtr)
	if arr == nil || int(partIndex) >= len(arr) {
		return -1
	}
	return arr[partIndex]
}
