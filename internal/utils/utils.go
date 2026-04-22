package utils

import "unsafe"

// Int32PtrToSlice 将 const int* 转为 []int32
func Int32PtrToSlice(ptr uintptr, length int) []int32 {
	if ptr == 0 || length <= 0 {
		return nil
	}
	return unsafe.Slice((*int32)(unsafe.Pointer(ptr)), length)
}

// Float32PtrToSlice 将 const float* 转为 []float32
func Float32PtrToSlice(ptr uintptr, length int) []float32 {
	if ptr == 0 || length <= 0 {
		return nil
	}
	return unsafe.Slice((*float32)(unsafe.Pointer(ptr)), length)
}

// Uint8PtrToSlice 将 const csmFlags* 转为 []uint8
func Uint8PtrToSlice(ptr uintptr, length int) []uint8 {
	if ptr == 0 || length <= 0 {
		return nil
	}
	return unsafe.Slice((*uint8)(unsafe.Pointer(ptr)), length)
}

// Vector4PtrToSlice 将 const csmVector4* 转为 [][4]float32
func Vector4PtrToSlice(ptr uintptr, length int) [][4]float32 {
	if ptr == 0 || length <= 0 {
		return nil
	}
	// csmVector4 内存布局为 [4]float32
	return unsafe.Slice((*[4]float32)(unsafe.Pointer(ptr)), length)
}

// GetOffscreenMasksByIndex 从 const int** 获取指定 offscreen 的遮罩列表
func GetOffscreenMasksByIndex(ptr uintptr, index int, count int) []int32 {
	if ptr == 0 || count <= 0 {
		return nil
	}
	// 二级指针：先读取第 index 个指针
	ptrToArray := *(*uintptr)(unsafe.Pointer(ptr + uintptr(index)*unsafe.Sizeof(uintptr(0))))
	return Int32PtrToSlice(ptrToArray, count)
}
