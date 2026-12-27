package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strings"
)

var (
	green      = color.NRGBA{0x18, 0xa0, 0x58, 0xff} // 界面主色
	deep       = color.NRGBA{0x0b, 0x5d, 0x38, 0xff}
	light      = color.NRGBA{0x5f, 0xdc, 0xa0, 0xff}
	white      = color.NRGBA{0xff, 0xff, 0xff, 0xff}
	black      = color.NRGBA{0, 0, 0, 0xff}
	trayTop    = color.NRGBA{0x27, 0xb5, 0x6c, 0xff} // 深浅背景上都看得清
	trayBottom = color.NRGBA{0x11, 0x84, 0x47, 0xff}
)

const tileRadius = 0.22

// proportions 是标志相对边长的比例。小尺寸凹槽更宽、图形更满。
type proportions struct{ height, gap, inset, corner, tip float64 }

var (
	largeMark = proportions{44.0 / 64, 5.5 / 64, 1.0 / 64, 9.0 / 64, 1.6 / 64}
	midMark   = proportions{46.0 / 64, 6.75 / 64, 0, 9.0 / 64, 1.2 / 64}
	smallMark = proportions{48.0 / 64, 8.0 / 64, 0, 9.0 / 64, 0.8 / 64}
)

func forSize(n float64) proportions {
	switch {
	case n <= 40:
		return smallMark
	case n < 64:
		return midMark
	}
	return largeMark
}

// vertex 是带圆角的顶点。
type vertex struct{ x, y, r float64 }

// mark 给出上下两半的顶点，坐标以 n×n 的格子为单位；横竖边全部落在整数格上。
func mark(n float64, p proportions) (upper, lower []vertex) {
	top := math.Round(n * (1 - p.height) / 2)
	bot := n - top
	arm := math.Max(1, math.Round((bot-top)/4))
	gap := grooveWidth(n, p.gap)
	left := math.Floor((n - gap) / 2) // 竖直凹槽
	in, slope := n*p.inset, n*8/64
	edge := func(y float64) float64 { return in + slope*(y-top)/(bot-top) } // 左侧斜边
	corner, tip := n*p.corner, n*p.tip
	upper = []vertex{
		{edge(top), top, corner}, {n - edge(top), top, corner},
		{n - edge(top+arm), top + arm, tip}, {left, top + arm, tip + gap},
		{left, bot - arm - gap, tip}, {edge(bot - arm - gap), bot - arm - gap, tip},
	}
	lower = []vertex{
		{n - edge(bot), bot, corner}, {edge(bot), bot, corner},
		{edge(bot - arm), bot - arm, tip}, {left + gap, bot - arm, tip + gap},
		{left + gap, top + arm + gap, tip}, {n - edge(top+arm+gap), top + arm + gap, tip},
	}
	return upper, lower
}

// grooveWidth 取与边长同奇偶的整数宽度，竖直凹槽才能居中；相差过多时宁可偏半格。
func grooveWidth(n, ratio float64) float64 {
	want := n * ratio
	w := n - 2*math.Round((n-want)/2)
	if w < 1 || math.Abs(w-want) > 0.75 {
		w = math.Max(1, math.Round(want))
	}
	return w
}

// arc 返回顶点处圆角的起点、终点与圆弧上的点；圆角大到相邻边放不下时按边长收小。
func arc(vs []vertex, i int) (a, b [2]float64, r float64, ccw bool) {
	p, c, q := vs[(i+len(vs)-1)%len(vs)], vs[i], vs[(i+1)%len(vs)]
	ux, uy, wx, wy := p.x-c.x, p.y-c.y, q.x-c.x, q.y-c.y
	lu, lw := math.Hypot(ux, uy), math.Hypot(wx, wy)
	half := math.Acos((ux*wx+uy*wy)/(lu*lw)) / 2
	t := math.Min(c.r/math.Tan(half), math.Min(lu, lw)/2)
	r = t * math.Tan(half)
	a = [2]float64{c.x + ux/lu*t, c.y + uy/lu*t}
	b = [2]float64{c.x + wx/lw*t, c.y + wy/lw*t}
	return a, b, r, ux*wy-uy*wx > 0
}

func path(vs []vertex) string {
	var s strings.Builder
	for i := range vs {
		a, b, r, ccw := arc(vs, i)
		cmd, sweep := "L", 1
		if i == 0 {
			cmd = "M"
		}
		if ccw {
			sweep = 0
		}
		fmt.Fprintf(&s, "%s%.4g %.4gA%.4g %.4g 0 0 %d %.4g %.4g", cmd, a[0], a[1], r, r, sweep, b[0], b[1])
	}
	return s.String() + "Z"
}

// flatten 把圆角折成短线段，移动 (dx, dy) 并放大 scale 倍。
func flatten(vs []vertex, dx, dy, scale float64) [][2]float64 {
	var out [][2]float64
	for i, c := range vs {
		a, b, r, _ := arc(vs, i)
		// 圆心在角平分线上
		mx, my := (a[0]+b[0])/2-c.x, (a[1]+b[1])/2-c.y
		l := math.Hypot(mx, my)
		if r < 1e-9 || l < 1e-9 {
			out = append(out, [2]float64{dx + c.x*scale, dy + c.y*scale})
			continue
		}
		d := math.Hypot(r, math.Hypot(a[0]-c.x, a[1]-c.y))
		ox, oy := c.x+mx/l*d, c.y+my/l*d
		from := math.Atan2(a[1]-oy, a[0]-ox)
		sweep := math.Remainder(math.Atan2(b[1]-oy, b[0]-ox)-from, 2*math.Pi)
		const steps = 24
		for k := 0; k <= steps; k++ {
			t := from + sweep*float64(k)/steps
			out = append(out, [2]float64{dx + (ox+r*math.Cos(t))*scale, dy + (oy+r*math.Sin(t))*scale})
		}
	}
	return out
}

// fill 用扫描线求每个像素的覆盖率并叠加颜色：每像素 16 条扫描线，水平方向精确。
func fill(img *image.NRGBA, poly [][2]float64, c color.NRGBA) {
	const lines = 16
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	cover := make([]float64, w)
	for y := 0; y < h; y++ {
		clear(cover)
		for s := 0; s < lines; s++ {
			sy := float64(y) + (float64(s)+0.5)/lines
			var xs []float64
			for i, p := range poly {
				q := poly[(i+1)%len(poly)]
				if (p[1] <= sy) != (q[1] <= sy) {
					xs = append(xs, p[0]+(sy-p[1])/(q[1]-p[1])*(q[0]-p[0]))
				}
			}
			sort.Float64s(xs)
			for i := 0; i+1 < len(xs); i += 2 {
				for x := max(0, int(xs[i])); x < w && float64(x) < xs[i+1]; x++ {
					cover[x] += (math.Min(xs[i+1], float64(x+1)) - math.Max(xs[i], float64(x))) / lines
				}
			}
		}
		for x, a := range cover {
			if a > 0 {
				img.SetNRGBA(x, y, over(img.NRGBAAt(x, y), c, math.Min(a, 1)))
			}
		}
	}
}

func over(dst, src color.NRGBA, a float64) color.NRGBA {
	da := float64(dst.A) / 255 * (1 - a)
	out := a + da
	mix := func(s, d uint8) uint8 { return uint8(math.Round((float64(s)*a + float64(d)*da) / out)) }
	return color.NRGBA{mix(src.R, dst.R), mix(src.G, dst.G), mix(src.B, dst.B), uint8(math.Round(out * 255))}
}

// markImage 画 size×size 的标志，边缘对齐到 grid 个像素。
func markImage(size, grid int, top, bottom color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	n := float64(size) / float64(grid)
	u, l := mark(n, forSize(n))
	fill(img, flatten(u, 0, 0, float64(grid)), top)
	fill(img, flatten(l, 0, 0, float64(grid)), bottom)
	return img
}

// tileImage 画带底色的应用图标；margin 是四周留白的比例，radius 是圆角比例（0 为直角，由系统裁切）。
func tileImage(size int, margin, radius float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	pad := math.Round(float64(size) * margin)
	side := float64(size) - 2*pad
	r := side * radius
	fill(img, flatten([]vertex{{0, 0, r}, {side, 0, r}, {side, side, r}, {0, side, r}}, pad, pad, 1), deep)
	inner := pad + math.Round(side*(1-tileScale(side))/2)
	n := float64(size) - 2*inner
	u, l := mark(n, forSize(n))
	fill(img, flatten(u, inner, inner, 1), white)
	fill(img, flatten(l, inner, inner, 1), light)
	return img
}

// tileScale 是标志占底板的比例，越小的图标占得越满。
func tileScale(side float64) float64 {
	switch {
	case side < 32:
		return 0.82
	case side < 64:
		return 0.78
	}
	return 0.74
}

func hex(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

func markSVG(p proportions, top, bottom color.NRGBA) string {
	u, l := mark(64, p)
	return fmt.Sprintf("<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 64 64\"><path d=\"%s\" fill=\"%s\"/><path d=\"%s\" fill=\"%s\"/></svg>\n", path(u), hex(top), path(l), hex(bottom))
}

func tileSVG() string {
	u, l := mark(64, largeMark)
	return fmt.Sprintf("<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 64 64\"><rect width=\"64\" height=\"64\" rx=\"%.4g\" fill=\"%s\"/><g transform=\"translate(8.32 8.32) scale(.74)\"><path d=\"%s\" fill=\"#fff\"/><path d=\"%s\" fill=\"%s\"/></g></svg>\n", 64*tileRadius, hex(deep), path(u), path(l), hex(light))
}
