package main

import (
	"flag"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

type pt struct{ x, y float64 }

func pointInPoly(p pt, poly []pt) bool {
	inside := false
	j := len(poly) - 1
	for i := 0; i < len(poly); i++ {
		if ((poly[i].y > p.y) != (poly[j].y > p.y)) &&
			(p.x < (poly[j].x-poly[i].x)*(p.y-poly[i].y)/(poly[j].y-poly[i].y)+poly[i].x) {
			inside = !inside
		}
		j = i
	}
	return inside
}

func inRoundedRect(x, y, size, radius float64) bool {
	if x < 0 || y < 0 || x >= size || y >= size {
		return false
	}
	cx := math.Max(radius, math.Min(size-radius, x))
	cy := math.Max(radius, math.Min(size-radius, y))
	dx := x - cx
	dy := y - cy
	return dx*dx+dy*dy <= radius*radius
}

func lerpColor(a, b color.RGBA, t float64) color.RGBA {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return color.RGBA{
		R: uint8(float64(a.R)*(1-t) + float64(b.R)*t),
		G: uint8(float64(a.G)*(1-t) + float64(b.G)*t),
		B: uint8(float64(a.B)*(1-t) + float64(b.B)*t),
		A: 255,
	}
}

func renderObsidianIcon(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	fSize := float64(size)
	radius := fSize * 0.22

	// Crystal facet polygons in normalized [0, 1] coordinates
	topLeft := []pt{{0.54, 0.11}, {0.26, 0.30}, {0.46, 0.44}}
	topRight := []pt{{0.54, 0.11}, {0.80, 0.33}, {0.46, 0.44}}
	midLeft := []pt{{0.26, 0.30}, {0.21, 0.69}, {0.43, 0.89}, {0.46, 0.44}}
	midRight := []pt{{0.80, 0.33}, {0.73, 0.76}, {0.46, 0.44}}
	botRight := []pt{{0.46, 0.44}, {0.73, 0.76}, {0.43, 0.89}}

	bgTop := color.RGBA{34, 29, 48, 255}
	bgBot := color.RGBA{20, 17, 29, 255}

	cTopLeft := color.RGBA{189, 156, 255, 255}
	cTopRight := color.RGBA{152, 108, 250, 255}
	cMidLeft := color.RGBA{112, 66, 219, 255}
	cMidRight := color.RGBA{134, 88, 242, 255}
	cBotRight := color.RGBA{77, 36, 168, 255}

	// 2x2 supersampling anti-aliasing
	samples := []pt{{0.25, 0.25}, {0.75, 0.25}, {0.25, 0.75}, {0.75, 0.75}}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var rSum, gSum, bSum, aSum int
			for _, sp := range samples {
				px := float64(x) + sp.x
				py := float64(y) + sp.y
				if !inRoundedRect(px, py, fSize, radius) {
					continue
				}
				nx := px / fSize
				ny := py / fSize
				np := pt{nx, ny}

				col := lerpColor(bgTop, bgBot, ny)
				switch {
				case pointInPoly(np, topLeft):
					col = lerpColor(cTopLeft, cTopRight, ny*0.6)
				case pointInPoly(np, topRight):
					col = lerpColor(cTopRight, cMidRight, ny*0.7)
				case pointInPoly(np, midRight):
					col = lerpColor(cMidRight, cBotRight, (ny-0.3))
				case pointInPoly(np, botRight):
					col = cBotRight
				case pointInPoly(np, midLeft):
					col = lerpColor(cMidLeft, cBotRight, (ny-0.25)*0.8)
				}

				rSum += int(col.R)
				gSum += int(col.G)
				bSum += int(col.B)
				aSum += 255
			}
			if aSum > 0 {
				n := len(samples)
				img.SetRGBA(x, y, color.RGBA{
					R: uint8(rSum / n),
					G: uint8(gSum / n),
					B: uint8(bSum / n),
					A: uint8(aSum / n),
				})
			}
		}
	}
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

func main() {
	fpkDir := flag.String("fpk-dir", "../fpk", "Path to fpk root directory")
	flag.Parse()

	icon64 := renderObsidianIcon(64)
	icon256 := renderObsidianIcon(256)

	targets := []struct {
		path string
		img  image.Image
	}{
		{filepath.Join(*fpkDir, "ICON.PNG"), icon64},
		{filepath.Join(*fpkDir, "ICON_256.PNG"), icon256},
		{filepath.Join(*fpkDir, "app", "ui", "images", "icon_64.png"), icon64},
		{filepath.Join(*fpkDir, "app", "ui", "images", "icon_256.png"), icon256},
	}

	for _, t := range targets {
		if err := savePNG(t.path, t.img); err != nil {
			panic(err)
		}
	}
}
