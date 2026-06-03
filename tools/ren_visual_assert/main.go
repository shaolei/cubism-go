package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/shaolei/cubism-go"
	renderer "github.com/shaolei/cubism-go/renderer/ebitengine"
	"github.com/shaolei/cubism-go/sound/normal"
)

type capture struct {
	name string
	bg   color.RGBA
	img  *image.RGBA
}

type game struct {
	model     *cubism.Model
	renderer  *renderer.Renderer
	width     int
	height    int
	scale     float64
	x         float64
	y         float64
	captureAt int
	frame     int
	done      bool
	outDir    string
	captures  []capture
	parts     []string
	assert    bool
}

func (g *game) Update() error {
	if g.done {
		return ebiten.Termination
	}
	return g.renderer.Update()
}

func (g *game) Draw(screen *ebiten.Image) {
	g.frame++
	if g.frame < g.captureAt {
		g.renderer.Draw(screen, renderer.WithBackground(g.captures[0].bg), renderer.WithScale(g.scale), renderer.WithPosition(g.x, g.y))
		return
	}

	for i := range g.captures {
		screen.Clear()
		g.renderer.Draw(screen, renderer.WithBackground(g.captures[i].bg), renderer.WithScale(g.scale), renderer.WithPosition(g.x, g.y))
		g.captures[i].img = readScreen(screen, g.width, g.height)
		if g.outDir != "" {
			if err := savePNG(filepath.Join(g.outDir, "ren_visual_"+g.captures[i].name+".png"), g.captures[i].img); err != nil {
				log.Fatal(err)
			}
		}
	}

	failed := g.printResults()
	g.done = true
	if failed && g.assert {
		os.Exit(1)
	}
}

func (g *game) Layout(int, int) (int, int) {
	return g.width, g.height
}

func (g *game) printResults() bool {
	partBounds := g.partBounds()
	gray := g.captures[0].img
	magenta := g.captures[1].img
	green := g.captures[2].img
	failed := false

	for _, part := range g.parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		bounds, ok := partBounds[part]
		if !ok || bounds.Empty() {
			fmt.Printf("FAIL part=%s reason=no_bounds\n", part)
			failed = true
			continue
		}
		grayStats := sample(gray, bounds, g.captures[0].bg)
		magentaInfluence := backgroundInfluence(gray, magenta, bounds, g.captures[0].bg, g.captures[1].bg)
		greenInfluence := backgroundInfluence(gray, green, bounds, g.captures[0].bg, g.captures[2].bg)
		fmt.Printf("METRIC part=%s bounds=%s dark=%.4f white=%.4f bgLike=%.4f avgRGB=(%.1f,%.1f,%.1f) bgInfluenceMagenta=%.4f bgInfluenceGreen=%.4f\n",
			part, rectString(bounds), grayStats.darkRatio, grayStats.whiteRatio, grayStats.bgLikeRatio,
			grayStats.avgR, grayStats.avgG, grayStats.avgB, magentaInfluence, greenInfluence)

		switch part {
		case "PartPupilL", "PartPupilR":
			if grayStats.darkRatio < 0.12 {
				fmt.Printf("FAIL part=%s reason=pupil_not_dark_enough threshold=0.1200 actual=%.4f\n", part, grayStats.darkRatio)
				failed = true
			}
			if grayStats.whiteRatio > 0.75 {
				fmt.Printf("FAIL part=%s reason=pupil_region_too_white threshold=0.7500 actual=%.4f\n", part, grayStats.whiteRatio)
				failed = true
			}
		case "PartNeck":
			if magentaInfluence > 0.08 || greenInfluence > 0.08 {
				fmt.Printf("FAIL part=%s reason=background_leaks_through threshold=0.0800 actual=(%.4f,%.4f)\n", part, magentaInfluence, greenInfluence)
				failed = true
			}
		}
	}

	if failed {
		fmt.Println("RESULT fail")
	} else {
		fmt.Println("RESULT pass")
	}
	return failed
}

func (g *game) partBounds() map[string]image.Rectangle {
	out := map[string]image.Rectangle{}
	core := g.model.GetCore()
	modelPtr := g.model.GetMoc().ModelPtr
	partIDs := core.GetPartIds(modelPtr)
	size, _, _ := core.GetCanvasInfo(modelPtr)
	renderW, renderH := limitedSize(int(size.X), int(size.Y), renderer.MaxRenderTargetSize)
	finalW := float64(g.height) * g.scale
	finalH := float64(g.height) * g.scale
	finalX := float64(g.width)/2 - finalW/2 + g.x
	finalY := float64(g.height)/2 - finalH/2 + g.y

	for _, part := range g.parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		have := false
		bounds := image.Rectangle{}
		for i, d := range g.model.GetDrawables() {
			parent := core.GetDrawableParentPartIndex(modelPtr, int32(i))
			if !partMatches(core, modelPtr, partIDs, parent, part) {
				continue
			}
			for _, p := range d.VertexPositions {
				sx := (float64(p.X) + 1) * float64(renderW) / 2
				sy := (1 - float64(p.Y)) * float64(renderH) / 2
				px := int(math.Round(finalX + sx*finalW/float64(renderW)))
				py := int(math.Round(finalY + sy*finalH/float64(renderH)))
				if !have {
					bounds = image.Rect(px, py, px+1, py+1)
					have = true
				} else {
					if px < bounds.Min.X {
						bounds.Min.X = px
					}
					if py < bounds.Min.Y {
						bounds.Min.Y = py
					}
					if px+1 > bounds.Max.X {
						bounds.Max.X = px + 1
					}
					if py+1 > bounds.Max.Y {
						bounds.Max.Y = py + 1
					}
				}
			}
		}
		if have {
			out[part] = bounds.Intersect(image.Rect(0, 0, g.width, g.height))
		}
	}
	return out
}

type stats struct {
	count                 int
	darkRatio, whiteRatio float64
	bgLikeRatio           float64
	avgR, avgG, avgB      float64
}

func sample(img *image.RGBA, r image.Rectangle, bg color.RGBA) stats {
	var s stats
	var dark, white, bgLike int
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := img.RGBAAt(x, y)
			s.count++
			s.avgR += float64(c.R)
			s.avgG += float64(c.G)
			s.avgB += float64(c.B)
			if c.R < 80 && c.G < 80 && c.B < 80 {
				dark++
			}
			if c.R > 220 && c.G > 220 && c.B > 220 {
				white++
			}
			if abs(int(c.R)-int(bg.R)) < 8 && abs(int(c.G)-int(bg.G)) < 8 && abs(int(c.B)-int(bg.B)) < 8 {
				bgLike++
			}
		}
	}
	if s.count > 0 {
		inv := 1 / float64(s.count)
		s.avgR *= inv
		s.avgG *= inv
		s.avgB *= inv
		s.darkRatio = float64(dark) * inv
		s.whiteRatio = float64(white) * inv
		s.bgLikeRatio = float64(bgLike) * inv
	}
	return s
}

func backgroundInfluence(a, b *image.RGBA, r image.Rectangle, bgA, bgB color.RGBA) float64 {
	bgDelta := (abs(int(bgA.R)-int(bgB.R)) + abs(int(bgA.G)-int(bgB.G)) + abs(int(bgA.B)-int(bgB.B))) / 3
	if bgDelta == 0 {
		return 0
	}
	var sum float64
	var count int
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ca := a.RGBAAt(x, y)
			cb := b.RGBAAt(x, y)
			sum += float64(abs(int(ca.R)-int(cb.R))+abs(int(ca.G)-int(cb.G))+abs(int(ca.B)-int(cb.B))) / 3
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return (sum / float64(count)) / float64(bgDelta)
}

func readScreen(screen *ebiten.Image, width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	pixels := make([]byte, width*height*4)
	screen.ReadPixels(pixels)
	copy(img.Pix, pixels)
	return img
}

func savePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func partMatches(core interface {
	GetPartParentPartIndex(uintptr, int32) int32
}, modelPtr uintptr, partIDs []string, partIndex int32, want string) bool {
	for partIndex != -1 {
		if int(partIndex) < len(partIDs) && strings.EqualFold(partIDs[partIndex], want) {
			return true
		}
		partIndex = core.GetPartParentPartIndex(modelPtr, partIndex)
	}
	return false
}

func limitedSize(width, height, maxSize int) (int, int) {
	if maxSize <= 0 {
		return width, height
	}
	longest := width
	if height > longest {
		longest = height
	}
	if longest <= maxSize {
		return width, height
	}
	scale := float64(maxSize) / float64(longest)
	return int(float64(width)*scale + 0.5), int(float64(height)*scale + 0.5)
}

func parseRGBA(s string) (color.RGBA, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return color.RGBA{}, fmt.Errorf("rgba must be r,g,b,a")
	}
	var out [4]uint8
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 || n > 255 {
			return color.RGBA{}, fmt.Errorf("invalid rgba component %q", p)
		}
		out[i] = uint8(n)
	}
	return color.RGBA{R: out[0], G: out[1], B: out[2], A: out[3]}, nil
}

func parseParams(s string) (map[string]float32, error) {
	out := map[string]float32{}
	s = strings.TrimSpace(s)
	if s == "" {
		return out, nil
	}
	for _, item := range strings.Split(s, ",") {
		parts := strings.SplitN(item, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid parameter assignment %q", item)
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 32)
		if err != nil {
			return nil, fmt.Errorf("invalid parameter value %q: %w", item, err)
		}
		out[strings.TrimSpace(parts[0])] = float32(value)
	}
	return out, nil
}

func rectString(r image.Rectangle) string {
	return fmt.Sprintf("%d,%d-%d,%d", r.Min.X, r.Min.Y, r.Max.X, r.Max.Y)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func main() {
	modelPath := flag.String("model", "", "path to .model3.json")
	libPath := flag.String("lib", "", "path to Cubism Core library")
	outDir := flag.String("out-dir", "", "optional output directory for rendered PNGs")
	width := flag.Int("width", 960, "screen width")
	height := flag.Int("height", 600, "screen height")
	scale := flag.Float64("scale", 2.5, "draw scale")
	x := flag.Float64("x", 0, "draw x offset")
	y := flag.Float64("y", 280, "draw y offset")
	parts := flag.String("parts", "PartPupilL,PartPupilR,PartNeck,PartTransparent,PartBrow,PartBrow2,PartHairShadow", "comma-separated part IDs")
	captureAt := flag.Int("capture-at", 8, "frame to capture")
	assert := flag.Bool("assert", true, "exit non-zero when built-in assertions fail")
	grayText := flag.String("gray", "128,128,128,255", "gray background rgba")
	magentaText := flag.String("magenta", "255,0,255,255", "magenta background rgba")
	greenText := flag.String("green", "0,255,0,255", "green background rgba")
	setParams := flag.String("set", "", "comma-separated parameter assignments, e.g. ParamEyeLOpen=0,ParamEyeROpen=0")
	flag.Parse()

	gray, err := parseRGBA(*grayText)
	if err != nil {
		log.Fatal(err)
	}
	magenta, err := parseRGBA(*magentaText)
	if err != nil {
		log.Fatal(err)
	}
	green, err := parseRGBA(*greenText)
	if err != nil {
		log.Fatal(err)
	}
	params, err := parseParams(*setParams)
	if err != nil {
		log.Fatal(err)
	}

	csm, err := cubism.NewCubism(*libPath)
	if err != nil {
		log.Fatal(err)
	}
	csm.LoadSound = normal.LoadSound
	model, err := csm.LoadModel(*modelPath)
	if err != nil {
		log.Fatal(err)
	}
	defer model.Close()
	for id, value := range params {
		model.SetParameterValue(id, value)
	}
	if len(params) > 0 {
		model.Update(0)
	}
	r, err := renderer.NewRenderer(model)
	if err != nil {
		log.Fatal(err)
	}

	ebiten.SetWindowSize(*width, *height)
	ebiten.SetWindowDecorated(false)
	g := &game{
		model: model, renderer: r, width: *width, height: *height, scale: *scale, x: *x, y: *y,
		captureAt: *captureAt, outDir: *outDir, assert: *assert,
		captures: []capture{{name: "gray", bg: gray}, {name: "magenta", bg: magenta}, {name: "green", bg: green}},
		parts:    strings.Split(*parts, ","),
	}
	if err := ebiten.RunGame(g); err != nil && err != ebiten.Termination {
		log.Fatal(err)
	}
}
