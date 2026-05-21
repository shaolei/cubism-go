package renderer

import (
	"fmt"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
)

// TextureManager manages GPU texture lifecycle, enabling texture sharing
// across multiple Renderer instances and providing handle-based lookups.
type TextureManager struct {
	mu       sync.RWMutex
	textures []*ebiten.Image
	pathToID map[string]int
}

// NewTextureManager creates a new texture manager.
func NewTextureManager() *TextureManager {
	return &TextureManager{
		textures: make([]*ebiten.Image, 0),
		pathToID: make(map[string]int),
	}
}

// Load loads a texture from disk and returns its handle.
// If the texture is already loaded, returns the existing handle.
func (tm *TextureManager) Load(path string) (int, error) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if id, ok := tm.pathToID[path]; ok {
		return id, nil
	}

	img, err := LoadPremultipliedTexture(path)
	if err != nil {
		return -1, fmt.Errorf("load texture %s: %w", path, err)
	}

	id := len(tm.textures)
	tm.textures = append(tm.textures, img)
	tm.pathToID[path] = id
	return id, nil
}

// Get returns the texture image for a handle, or nil.
func (tm *TextureManager) Get(id int) *ebiten.Image {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	if id >= 0 && id < len(tm.textures) {
		return tm.textures[id]
	}
	return nil
}

// GetByPath returns the texture image for a path, loading it if necessary.
func (tm *TextureManager) GetByPath(path string) (*ebiten.Image, error) {
	id, err := tm.Load(path)
	if err != nil {
		return nil, err
	}
	return tm.Get(id), nil
}

// Len returns the number of loaded textures.
func (tm *TextureManager) Len() int {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return len(tm.textures)
}

// Close releases all textures.
func (tm *TextureManager) Close() {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	for _, img := range tm.textures {
		img.Dispose()
	}
	tm.textures = nil
	tm.pathToID = nil
}
