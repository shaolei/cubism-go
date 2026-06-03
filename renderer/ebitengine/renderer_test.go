package renderer

import "testing"

func TestLimitedRenderTargetSizeKeepsSmallCanvas(t *testing.T) {
	old := MaxRenderTargetSize
	MaxRenderTargetSize = 2048
	defer func() { MaxRenderTargetSize = old }()

	w, h := limitedRenderTargetSize(1224, 708)
	if w != 1224 || h != 708 {
		t.Fatalf("limitedRenderTargetSize() = %dx%d, want 1224x708", w, h)
	}
}

func TestLimitedRenderTargetSizeScalesLongestEdge(t *testing.T) {
	old := MaxRenderTargetSize
	MaxRenderTargetSize = 2048
	defer func() { MaxRenderTargetSize = old }()

	w, h := limitedRenderTargetSize(5200, 7000)
	if w != 1521 || h != 2048 {
		t.Fatalf("limitedRenderTargetSize() = %dx%d, want 1521x2048", w, h)
	}
}

func TestLimitedRenderTargetSizeCanBeDisabled(t *testing.T) {
	old := MaxRenderTargetSize
	MaxRenderTargetSize = 0
	defer func() { MaxRenderTargetSize = old }()

	w, h := limitedRenderTargetSize(5200, 7000)
	if w != 5200 || h != 7000 {
		t.Fatalf("limitedRenderTargetSize() = %dx%d, want 5200x7000", w, h)
	}
}

func TestIncludeDrawableBounds(t *testing.T) {
	minX, minY, maxX, maxY := includeDrawableBounds(nil, 100, 100, -100, -100)
	if minX != 100 || minY != 100 || maxX != -100 || maxY != -100 {
		t.Fatalf("empty bounds changed to (%f,%f,%f,%f)", minX, minY, maxX, maxY)
	}
}
