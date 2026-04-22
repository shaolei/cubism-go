# Cubism-go 缺失渲染功能在 Ebiten 上的实现可行性分析报告

## 执行摘要

本报告分析 Cubism SDK 官方 Native Framework 中缺失的渲染功能，在 Ebiten 引擎上的实现可行性。基于对 Ebiten 源码的深入分析，**大部分缺失功能都可以通过 Ebiten 的现有能力实现**，包括 Blend 模式、Multiply/Screen Color 颜色变换等。Offscreen 渲染需要特定的实现策略。

---

## 1. 缺失功能总览

根据上一报告分析，cubism-go 在渲染层面的主要缺失功能：

| 功能 | 官方 SDK 版本 | 重要性 |
|------|--------------|--------|
| Blend 模式 (Normal/Additive/Multiplicative) | 5-r.5 | 🔴 高 |
| Multiply Color / Screen Color | 5-r.5 | 🔴 高 |
| Offscreen 渲染 | 5-r.5 | 🟡 中 |
| 高精度遮罩 (High Precision Mask) | 历史功能 | 🟡 中 |
| 各向异性过滤 (Anisotropic Filtering) | 历史功能 | 🟢 低 |

---

## 2. Ebiten 渲染能力分析

### 2.1 Blend 模式支持

**Ebiten 能力：✅ 完全支持**

Ebiten 提供了非常灵活的 Blend 系统：

```go
// Ebiten Blend 结构体定义 (blend.go)
type Blend struct {
    BlendFactorSourceRGB        BlendFactor
    BlendFactorSourceAlpha      BlendFactor
    BlendFactorDestinationRGB   BlendFactor
    BlendFactorDestinationAlpha BlendFactor
    BlendOperationRGB           BlendOperation
    BlendOperationAlpha         BlendOperation
}
```

**支持的 Blend Factor：**
- `BlendFactorZero` / `BlendFactorOne`
- `BlendFactorSourceColor` / `BlendFactorOneMinusSourceColor`
- `BlendFactorSourceAlpha` / `BlendFactorOneMinusSourceAlpha`
- `BlendFactorDestinationColor` / `BlendFactorOneMinusDestinationColor`
- `BlendFactorDestinationAlpha` / `BlendFactorOneMinusDestinationAlpha`

**支持的 Blend Operation：**
- `BlendOperationAdd` - 加法混合
- `BlendOperationSubtract` - 减法混合
- `BlendOperationReverseSubtract` - 反向减法
- `BlendOperationMin` - 取最小值
- `BlendOperationMax` - 取最大值

**预设 Blend 模式：**
```go
BlendSourceOver      // 正常 Alpha 混合 (Normal)
BlendLighter         // 加法混合 (Additive)
BlendMultiply        // 乘法混合 (Multiplicative)
BlendCopy, BlendClear, BlendXor  // 等其他模式
```

**Cubism Blend 模式映射：**

| Cubism Blend Mode | Ebiten 实现 |
|------------------|-------------|
| Normal | `BlendSourceOver` |
| Additive | `BlendLighter` 或自定义 Blend |
| Multiplicative | 自定义 Blend |

**实现示例：**
```go
// Multiplicative Blend 实现
multiplicativeBlend := ebiten.Blend{
    BlendFactorSourceRGB:        ebiten.BlendFactorDestinationColor,
    BlendFactorSourceAlpha:      ebiten.BlendFactorDestinationColor,
    BlendFactorDestinationRGB:   ebiten.BlendFactorZero,
    BlendFactorDestinationAlpha: ebiten.BlendFactorZero,
    BlendOperationRGB:           ebiten.BlendOperationAdd,
    BlendOperationAlpha:         ebiten.BlendOperationAdd,
}

op := &ebiten.DrawTrianglesOptions{
    Blend: multiplicativeBlend,
}
```

**结论：Blend 模式 ✅ 可完全实现**

---

### 2.2 Multiply Color / Screen Color 支持

**Ebiten 能力：✅ 可通过 Shader 完全实现**

Cubism 官方着色器中的颜色混合公式：
```glsl
// 官方 GLSL 实现 (FragShaderSrcBlend.frag)
texColor.rgb = texColor.rgb * u_multiplyColor.rgb;
texColor.rgb = texColor.rgb + u_screenColor.rgb - (texColor.rgb * u_screenColor.rgb);
```

**Ebiten Kage Shader 实现：**

```kage
//kage:unit pixels

package main

var MultiplyColor vec4
var ScreenColor vec4

func Fragment(dstPos vec4, srcPos vec2, col vec4) vec4 {
    texColor := imageSrc0At(srcPos)
    
    // Multiply Color
    texColor.rgb = texColor.rgb * MultiplyColor.rgb
    
    // Screen Color (Screen blend formula)
    texColor.rgb = texColor.rgb + ScreenColor.rgb - (texColor.rgb * ScreenColor.rgb)
    
    return texColor
}
```

**使用方式：**
```go
// 创建着色器
shader, err := ebiten.NewShader(shaderSrc)

// 绘制时传入 Uniforms
op := &ebiten.DrawRectShaderOptions{
    Uniforms: map[string]any{
        "MultiplyColor": []float32{1.0, 0.5, 0.5, 1.0}, // 示例：红色乘算
        "ScreenColor":   []float32{0.0, 0.0, 0.0, 0.0}, // 无屏幕色
    },
}

dst.DrawRectShader(width, height, shader, op)
```

**与 colorm 包结合：**

Ebiten 的 `colorm` 包提供了 ColorM 矩阵变换，可以用于颜色变换：

```go
import "github.com/hajimehoshi/ebiten/v2/colorm"

// Multiply Color 等效实现
colorM := colorm.ColorM{}
colorM.Scale(multiplyR, multiplyG, multiplyB, 1.0)
// Screen Color 需要通过自定义 Shader 实现

colorm.DrawTriangles(dst, vertices, indices, img, colorM, &colorm.DrawTrianglesOptions{
    Blend: ebiten.BlendSourceOver,
})
```

**结论：Multiply/Screen Color ✅ 可完全实现**

---

### 2.3 Offscreen 渲染支持

**Ebiten 能力：✅ 支持，但需特定策略**

Ebiten 中的 Offscreen 渲染概念：
- Ebiten 的 `Image` 本身就是一种 Offscreen 渲染目标
- 可以通过 `NewImage()` 创建任意大小的离屏渲染目标
- 渲染到 Offscreen 的方式是 `DrawImage()` 或 `DrawTriangles()` 到该 Image

**Cubism Offscreen 功能分析：**

官方 SDK 的 Offscreen 渲染用于：
1. **遮罩预处理** - 将遮罩绘制到独立缓冲区
2. **层叠渲染** - 部分部件先渲染到纹理，再与主场景混合
3. **多级 Offscreen** - 支持 Offscreen 嵌套 (Parent/Old Offscreen 链)

**Ebiten 实现策略：**

```go
type Renderer struct {
    // 现有缓冲区
    fb, mb, surface *ebiten.Image
    
    // 新增：Offscreen 渲染目标管理
    offscreenTargets []*ebiten.Image
    offscreenStack   []int  // 当前渲染目标索引栈
}

// 创建 Offscreen 渲染目标
func (r *Renderer) CreateOffscreenTarget(width, height int) int {
    img := ebiten.NewImage(width, height)
    r.offscreenTargets = append(r.offscreenTargets, img)
    return len(r.offscreenTargets) - 1
}

// 切换到 Offscreen 渲染
func (r *Renderer) PushOffscreen(index int) {
    r.offscreenStack = append(r.offscreenStack, index)
}

// 返回上一级
func (r *Renderer) PopOffscreen() {
    if len(r.offscreenStack) > 0 {
        r.offscreenStack = r.offscreenStack[:len(r.offscreenStack)-1]
    }
}

// 获取当前渲染目标
func (r *Renderer) CurrentTarget() *ebiten.Image {
    if len(r.offscreenStack) == 0 {
        return r.surface
    }
    return r.offscreenTargets[r.offscreenStack[len(r.offscreenStack)-1]]
}
```

**嵌套 Offscreen 支持：**

Cubism 5-r.5 新增的 Parent/Old Offscreen 链可以通过栈结构实现：

```go
// 渲染流程中的 Offscreen 切换
for _, index := range sortedIndices {
    d := drawables[index]
    
    // 如果有 Offscreen 需求
    if d.OffscreenIndex >= 0 {
        // 保存当前状态
        renderer.PushOffscreen(d.OffscreenIndex)
        
        // 渲染到 Offscreen
        target := renderer.CurrentTarget()
        target.DrawTriangles(vertices, indices, texture, options)
        
        // 恢复状态
        renderer.PopOffscreen()
        
        // 将 Offscreen 结果作为纹理绘制
        offscreenTexture := renderer.offscreenTargets[d.OffscreenIndex]
        surface.DrawImage(offscreenTexture, blendOptions)
    }
}
```

**限制说明：**
- Ebiten 的 Image 是基于纹理图集(atlas)管理的，频繁创建/销毁大尺寸 Image 可能影响性能
- 建议复用 Offscreen Image，避免每帧创建

**结论：Offscreen 渲染 ✅ 可实现，需注意性能优化**

---

### 2.4 高精度遮罩 (High Precision Mask)

**Ebiten 能力：✅ 可通过 Shader 配置**

高精度遮罩主要涉及：
1. **浮点精度** - 片段着色器中使用高精度浮点
2. **抗锯齿** - 边缘柔化

**Ebiten Kage Shader 精度：**

Kage 着色器语言自动处理精度问题：
- 内部使用 `highp float` (OpenGL ES)
- 现代桌面平台使用完整 32-bit 浮点

**抗锯齿实现：**

当前 cubism-go 渲染器已使用 `AntiAlias: true`：

```go
colorm.DrawTriangles(r.surface, vertices, indices, texture, colorM, &colorm.DrawTrianglesOptions{
    AntiAlias: true,  // 已启用抗锯齿
})
```

**结论：高精度遮罩 ✅ 已部分支持，可进一步优化**

---

### 2.5 各向异性过滤 (Anisotropic Filtering)

**Ebiten 能力：⚠️ 有限支持**

Ebiten 的 Filter 选项：
```go
const (
    FilterNearest Filter = iota  // 最近邻
    FilterLinear                  // 双线性
    FilterPixelated              // 像素化
)
```

**分析：**
- Ebiten 目前**没有直接提供各向异性过滤 (Anisotropic Filtering)** API
- 但 `FilterLinear` 在 3D 变换下会自动使用 Mipmap
- 对于 Cubism 这种主要 2D 变换的场景，各向异性过滤需求较低

**可能的解决方案：**
1. 使用自定义 Shader 实现简单的各向异性采样
2. 依赖 Ebiten 内部 Mipmap 机制

**结论：各向异性过滤 ⚠️ 无原生支持，需求优先级低**

---

## 3. 功能实现可行性汇总

| 功能 | 可行性 | 实现难度 | 备注 |
|------|--------|----------|------|
| **Blend 模式** | ✅ 完全支持 | ⭐ 简单 | 直接使用 Ebiten Blend API |
| **Multiply Color** | ✅ 完全支持 | ⭐⭐ 中等 | 通过 Shader 或 ColorM 实现 |
| **Screen Color** | ✅ 完全支持 | ⭐⭐ 中等 | 需要自定义 Shader |
| **Offscreen 渲染** | ✅ 支持 | ⭐⭐⭐ 复杂 | 需设计 Offscreen 管理器 |
| **高精度遮罩** | ✅ 已支持 | ⭐ 简单 | 启用 AntiAlias 选项 |
| **各向异性过滤** | ⚠️ 有限 | ⭐⭐⭐⭐ 困难 | 无原生 API，优先级低 |

---

## 4. 实现建议

### 4.1 优先级排序

**Phase 1 (立即实现)：**
1. Blend 模式支持 - 约 1-2 天
2. Multiply/Screen Color - 约 2-3 天

**Phase 2 (近期实现)：**
3. Offscreen 渲染框架 - 约 1 周

**Phase 3 (可选)：**
4. 各向异性过滤 - 视需求决定

### 4.2 推荐实现方案

#### Blend 模式实现

修改 `renderer/ebitengine/renderer.go`：

```go
// 根据 Drawable 的 BlendMode 选择 Blend 配置
func getBlendMode(mode cubism.BlendMode) ebiten.Blend {
    switch mode {
    case cubism.BlendModeAdditive:
        return ebiten.BlendLighter
    case cubism.BlendModeMultiplicative:
        return ebiten.Blend{
            BlendFactorSourceRGB:        ebiten.BlendFactorDestinationColor,
            BlendFactorSourceAlpha:      ebiten.BlendFactorDestinationColor,
            BlendFactorDestinationRGB:   ebiten.BlendFactorZero,
            BlendFactorDestinationAlpha: ebiten.BlendFactorZero,
            BlendOperationRGB:           ebiten.BlendOperationAdd,
            BlendOperationAlpha:         ebiten.BlendOperationAdd,
        }
    default: // Normal
        return ebiten.BlendSourceOver
    }
}
```

#### Multiply/Screen Color Shader

创建 `color_blend.kage`：

```kage
//kage:unit pixels

package main

var MultiplyColor vec4
var ScreenColor vec4
var BaseOpacity float

func Fragment(dstPos vec4, srcPos vec2, col vec4) vec4 {
    texColor := imageSrc0At(srcPos)
    
    // 应用 Multiply Color
    texColor.rgb = texColor.rgb * MultiplyColor.rgb
    
    // 应用 Screen Color: 1 - (1-a)*(1-b) = a + b - a*b
    texColor.rgb = texColor.rgb + ScreenColor.rgb - (texColor.rgb * ScreenColor.rgb)
    
    // 应用基础透明度
    texColor.a = texColor.a * BaseOpacity * col.a
    
    return texColor
}
```

#### Offscreen 管理器设计

```go
package renderer

// OffscreenManager 管理 Offscreen 渲染目标
type OffscreenManager struct {
    targets []*ebiten.Image
    stack   []int
}

func NewOffscreenManager() *OffscreenManager {
    return &OffscreenManager{
        targets: make([]*ebiten.Image, 0),
        stack:   make([]int, 0),
    }
}

func (om *OffscreenManager) GetOrCreate(index, width, height int) *ebiten.Image {
    // 复用或创建新的 Offscreen 目标
    for len(om.targets) <= index {
        om.targets = append(om.targets, nil)
    }
    
    if om.targets[index] == nil || 
       om.targets[index].Bounds().Dx() != width ||
       om.targets[index].Bounds().Dy() != height {
        om.targets[index] = ebiten.NewImage(width, height)
    }
    
    return om.targets[index]
}
```

---

## 5. 技术限制说明

### 5.1 Ebiten 的设计哲学限制

1. **2D 优先** - Ebiten 是 2D 游戏引擎，没有 OpenGL/Vulkan 那种低级别控制
2. **跨平台抽象** - 某些高级 GPU 特性可能被抽象层隐藏
3. **性能优化** - 内部纹理图集机制可能影响 Offscreen 性能

### 5.2 不可实现的功能

| 功能 | 原因 |
|------|------|
| 自定义采样器状态 | Ebiten 不暴露底层采样器配置 |
| 计算着色器 (Compute Shader) | Kage 不支持 Compute Shader |
| 几何着色器 (Geometry Shader) | Kage 不支持 Geometry Shader |

---

## 6. 结论

**总体评估：Ebiten 完全能够支撑 Cubism SDK 的所有核心渲染需求。**

- ✅ **Blend 模式**：原生 API 支持，实现简单
- ✅ **Multiply/Screen Color**：通过 Kage Shader 完全可实现
- ✅ **Offscreen 渲染**：通过 Image 作为渲染目标实现
- ✅ **高精度遮罩**：已部分支持
- ⚠️ **各向异性过滤**：需求低，可忽略

**建议：**
1. 优先实现 Blend 模式和颜色变换（预计 1 周内完成）
2. 重构渲染器以支持 Offscreen（预计 1-2 周）
3. 在保持纯 Go 技术栈的同时，充分利用 Ebiten 的跨平台能力

**代码量估算：**
- Blend 模式：~50 行
- Multiply/Screen Color Shader：~30 行 + 集成代码 ~100 行
- Offscreen 管理器：~200 行
- 总计：约 400-500 行代码可实现全部缺失渲染功能
