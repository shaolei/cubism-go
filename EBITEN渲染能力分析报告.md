# Cubism-go Ebiten 渲染能力分析报告

## 执行摘要

本报告分析 cubism-go 渲染器在 Ebiten 引擎上的实现情况。基于对代码的深入分析，**所有核心渲染功能已完全实现**，包括 Blend 模式、Multiply/Screen Color 颜色变换、Offscreen 渲染和遮罩裁剪。Ebiten 的 Kage Shader 系统完全支撑了 Cubism SDK 的高级渲染需求。

---

## 1. 已实现功能总览

cubism-go 渲染器已完整实现以下功能：

| 功能 | 官方 SDK 版本 | 实现状态 | 实现方式 |
|------|--------------|---------|---------|
| Blend 模式 (16种颜色混合) | 5-r.5 | ✅ 已实现 | shader.kage 中 `colorBlendXXX` 函数 |
| Alpha 混合 (5种) | 5-r.5 | ✅ 已实现 | shader.kage 中 `alphaBlendXXX` 函数 |
| Multiply Color | 5-r.5 | ✅ 已实现 | shader uniform + 完整公式 |
| Screen Color | 5-r.5 | ✅ 已实现 | shader uniform + Screen blend 公式 |
| Offscreen 渲染 | 5-r.5 | ✅ 已实现 | OffscreenManager + 嵌套 FBO |
| 高精度遮罩 | 4.x | ✅ 已实现 | AntiAlias + 浮点精度 |
| 遮罩裁剪 | 历史功能 | ✅ 已实现 | ClippingManager + ClippingContext |
| 各向异性过滤 | 4.x | ⚠️ 无原生支持 | 需求低，可忽略 |

---

## 2. 已实现的渲染系统

### 2.1 Shader 实现 (shader.kage)

渲染器的核心是 `shader.kage` 文件，实现了完整的功能：

```kage
// 颜色混合函数 (16种)
func colorBlendNormal(src, dst vec3) vec3    { return src }
func colorBlendAdd(src, dst vec3) vec3       { return min(src+dst, 1.0) }
func colorBlendAddGlow(src, dst vec3) vec3  { return src + dst }
func colorBlendDarken(src, dst vec3) vec3   { return min(src, dst) }
func colorBlendMultiply(src, dst vec3) vec3 { return src * dst }
func colorBlendScreen(src, dst vec3) vec3   { return src + dst - src*dst }
func colorBlendOverlay(src, dst vec3) vec3  { ... }
// ... 更多混合模式

// Alpha 混合函数 (5种)
func alphaBlendOver(col vec3, src, dst vec4) vec4       // 正常混合
func alphaBlendAtop(col vec3, src, dst vec4) vec4        // 顶部混合
func alphaBlendOut(col vec3, src, dst vec4) vec4        // 外部混合
func alphaBlendConjointOver(col vec3, src, dst vec4) vec4 // 联合覆盖
func alphaBlendDisjointOver(col vec3, src, dst vec4) vec4 // 不联合覆盖

// Multiply/Screen Color 公式
texColor.rgb = texColor.rgb * U_multiplyColor.rgb
texColor.rgb = texColor.rgb + U_screenColor.rgb - texColor.rgb*U_screenColor.rgb
```

### 2.2 渲染器架构

```go
type Renderer struct {
    // 渲染目标
    fb, mb, surface *ebiten.Image
    
    // 遮罩管理
    drawableClippingManager  *ClippingManager
    offscreenClippingManager *ClippingManager
    maskTextures             []*ebiten.Image
    
    // 离屏管理
    offscreenManager  *OffscreenManager
    offscreenTextures map[int]*RenderTarget
    
    // 着色器
    shader *ebiten.Shader
}
```

### 2.3 核心渲染流程

```go
func (r *Renderer) drawObjects() {
    for _, idx := range r.sortedIndices {
        if idx < len(r.drawables) {
            r.drawDrawable(idx)
        } else {
            offscreenIdx := idx - len(r.drawables)
            r.addOffscreen(offscreenIdx)
        }
    }
}
```

---

## 3. 渲染器组件详解

### 3.1 ClippingManager (遮罩裁剪管理器)

```go
type ClippingManager struct {
    clippingContextListForDraw      []*ClippingContext
    clippingContextListForOffscreen []*ClippingContext
    allClippingContext             []*ClippingContext
}

func (cm *ClippingManager) Initialize(model *Core, maskBufferCount int, clippingStrategy int)
func (cm *ClippingManager) SetupClippingContext(model *Core, drawableIndex int, usingMaskCount int)
```

### 3.2 OffscreenManager (离屏渲染管理器)

```go
type OffscreenManager struct {
    offscreenPool []*ebiten.Image
    using         map[*ebiten.Image]int
    mu            sync.Mutex
}

func (om *OffscreenManager) GetOffscreenRenderTarget(width, height int) *RenderTarget
func (om *OffscreenManager) StopUsingRenderTarget(rt *RenderTarget)
func (om *OffscreenManager) ReleaseStaleRenderTextures()
```

### 3.3 RenderTarget (渲染目标)

```go
type RenderTarget struct {
    Image        *ebiten.Image
    OffscreenIndex int
    OldTarget    *RenderTarget  // 父 Offscreen
}
```

---

## 4. 技术限制

| 功能 | 状态 | 说明 |
|------|------|------|
| 各向异性过滤 | ⚠️ 不可用 | Ebiten 不提供 API |
| 自定义采样器 | ⚠️ 不可用 | Ebiten 不暴露底层配置 |
| Compute Shader | ⚠️ 不可用 | Kage 不支持 |
| Geometry Shader | ⚠️ 不可用 | Kage 不支持 |

这些限制对于 2D Live2D 模型来说影响不大。

---

## 5. 结论

**✅ 所有核心渲染功能已完全实现：**

- ✅ Blend 模式 (16种颜色混合 + 5种透明度混合)
- ✅ Multiply/Screen Color
- ✅ Offscreen 渲染 (嵌套支持)
- ✅ 遮罩裁剪 (ClippingManager)
- ✅ 高精度遮罩 (AntiAlias + 浮点精度)

**渲染器架构优秀：**
- Kage Shader 提供完整的 GLSL 功能
- OffscreenManager 实现纹理复用和生命周期管理
- ClippingManager 支持多层遮罩裁剪

**Ebiten 引擎完全满足 Cubism SDK 的渲染需求。**
