package renderer

import (
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
)

// RenderTarget 封装一个离屏渲染目标
type RenderTarget struct {
	Image  *ebiten.Image
	Width  int
	Height int
	// 用于恢复的旧 FBO（在 Ebitengine 中由 currentFBO 管理，此处记录旧目标）
	OldTarget *RenderTarget
	// 所属的 Offscreen 索引
	OffscreenIndex int
}

// OffscreenManager 管理离屏渲染目标的池
type OffscreenManager struct {
	pool        sync.Pool
	mu          sync.Mutex
	activeCount int
	maxActive   int
}

// NewOffscreenManager 创建一个新的离屏管理器
func NewOffscreenManager() *OffscreenManager {
	return &OffscreenManager{
		pool: sync.Pool{
			New: func() interface{} {
				return &RenderTarget{}
			},
		},
	}
}

// GetOffscreenRenderTarget 获取指定尺寸的渲染目标（从池中复用或新建）
func (m *OffscreenManager) GetOffscreenRenderTarget(width, height int) *RenderTarget {
	m.mu.Lock()
	defer m.mu.Unlock()

	// 尝试从池中获取
	rt := m.pool.Get().(*RenderTarget)
	if rt.Image != nil && (rt.Width != width || rt.Height != height) {
		// 尺寸不匹配，需要新建
		rt.Image.Dispose()
		rt.Image = nil
	}
	if rt.Image == nil {
		rt.Image = ebiten.NewImage(width, height)
		rt.Width = width
		rt.Height = height
	}
	rt.OldTarget = nil
	m.activeCount++
	if m.activeCount > m.maxActive {
		m.maxActive = m.activeCount
	}
	return rt
}

// StopUsingRenderTarget 标记渲染目标不再使用（放回池中）
func (m *OffscreenManager) StopUsingRenderTarget(rt *RenderTarget) {
	if rt == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	// 清空图像内容（可选）
	rt.Image.Clear()
	m.pool.Put(rt)
	m.activeCount--
}

// ReleaseStaleRenderTextures 释放多余的渲染目标，使池大小保持在 maxActive
func (m *OffscreenManager) ReleaseStaleRenderTextures() {
	m.mu.Lock()
	defer m.mu.Unlock()

	// 在 Ebitengine 中，sync.Pool 会自动管理，这里只需重置计数
	// 如果需要主动清理，可调用 runtime.GC()，但通常不需要
	m.maxActive = m.activeCount
}

// GetCurrentActiveCount 返回当前活跃的渲染目标数量
func (m *OffscreenManager) GetCurrentActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeCount
}

// GetMaxActiveCount 返回历史最大活跃数量
func (m *OffscreenManager) GetMaxActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.maxActive
}
