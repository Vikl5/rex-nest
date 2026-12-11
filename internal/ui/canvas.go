package ui

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"math"
	"strings"
)

// RGBA is a colour with channels 0-255 and alpha 0-1.
type RGBA [4]float64

func rgb(r, g, b float64) RGBA { return RGBA{r, g, b, 1} }

func withAlpha(c RGBA, a float64) RGBA { return RGBA{c[0], c[1], c[2], a} }

func clamp01(v float64) float64 { return max(0, min(1, v)) }

// clampByte clamps v to 0–255 and rounds it to the nearest integer, ties to even.
func clampByte(v float64) uint8 { return uint8(math.RoundToEven(max(0, min(255, v)))) }

// Canvas is an RGBA image drawn with anti-aliased shapes, for kitty graphics.
type Canvas struct {
	w, h int
	px   []uint8
}

func newCanvas(w, h float64) *Canvas {
	cw, ch := max(1, int(math.Round(w))), max(1, int(math.Round(h)))
	return &Canvas{w: cw, h: ch, px: make([]uint8, cw*ch*4)}
}

func (cv *Canvas) plot(x, y int, c RGBA, a float64) {
	a *= c[3]
	if a <= 0.004 || x < 0 || y < 0 || x >= cv.w || y >= cv.h {
		return
	}
	i := (y*cv.w + x) * 4
	p := cv.px
	da := float64(p[i+3]) / 255
	oa := a + da*(1-a)
	for k := range 3 {
		p[i+k] = clampByte((c[k]*a + float64(p[i+k])*da*(1-a)) / oa)
	}
	p[i+3] = clampByte(oa * 255)
}

// each calls fn for every pixel in the box, with the pixel's centre.
func (cv *Canvas) each(x0, y0, x1, y1 float64, fn func(px, py int, fx, fy float64)) {
	for y := max(0, int(math.Floor(y0))); y < min(cv.h, int(math.Ceil(y1))); y++ {
		for x := max(0, int(math.Floor(x0))); x < min(cv.w, int(math.Ceil(x1))); x++ {
			fn(x, y, float64(x)+0.5, float64(y)+0.5)
		}
	}
}

func (cv *Canvas) roundRect(x, y, w, h, r float64, fill, stroke *RGBA, width float64) {
	cx, cy := x+w/2, y+h/2
	cv.each(x-1, y-1, x+w+1, y+h+1, func(px, py int, fx, fy float64) {
		qx := math.Abs(fx-cx) - w/2 + r
		qy := math.Abs(fy-cy) - h/2 + r
		d := math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - r
		if fill != nil {
			cv.plot(px, py, *fill, clamp01(0.5-d))
		}
		if stroke != nil {
			cv.plot(px, py, *stroke, clamp01(width/2+0.5-math.Abs(d+width/2)))
		}
	})
}

func (cv *Canvas) polyline(pts [][2]float64, width float64, c RGBA) {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range pts {
		minX, maxX = min(minX, p[0]), max(maxX, p[0])
		minY, maxY = min(minY, p[1]), max(maxY, p[1])
	}
	pad := width + 2
	bx := max(0, int(math.Floor(minX-pad)))
	by := max(0, int(math.Floor(minY-pad)))
	bw := min(cv.w, int(math.Ceil(maxX+pad))) - bx
	bh := min(cv.h, int(math.Ceil(maxY+pad))) - by
	if bw <= 0 || bh <= 0 {
		return
	}
	mask := make([]float64, bw*bh)
	for s := 1; s < len(pts); s++ {
		ax, ay := pts[s-1][0], pts[s-1][1]
		qx, qy := pts[s][0], pts[s][1]
		dx, dy := qx-ax, qy-ay
		l2 := dx*dx + dy*dy
		if l2 == 0 {
			l2 = 1
		}
		cv.each(min(ax, qx)-pad, min(ay, qy)-pad, max(ax, qx)+pad, max(ay, qy)+pad, func(px, py int, fx, fy float64) {
			t := clamp01(((fx-ax)*dx + (fy-ay)*dy) / l2)
			d := math.Hypot(fx-ax-t*dx, fy-ay-t*dy)
			if i := (py-by)*bw + (px - bx); i >= 0 && i < len(mask) {
				mask[i] = max(mask[i], clamp01(width/2+0.5-d))
			}
		})
	}
	for y := range bh {
		for x := range bw {
			if m := mask[y*bw+x]; m != 0 {
				cv.plot(bx+x, by+y, c, m)
			}
		}
	}
}

func (cv *Canvas) triangle(pts [3][2]float64, c RGBA) {
	area := (pts[1][0]-pts[0][0])*(pts[2][1]-pts[0][1]) - (pts[2][0]-pts[0][0])*(pts[1][1]-pts[0][1])
	sign := 1.0
	if area < 0 {
		sign = -1
	}
	minX := min(pts[0][0], pts[1][0], pts[2][0])
	maxX := max(pts[0][0], pts[1][0], pts[2][0])
	minY := min(pts[0][1], pts[1][1], pts[2][1])
	maxY := max(pts[0][1], pts[1][1], pts[2][1])
	cv.each(minX-1, minY-1, maxX+1, maxY+1, func(px, py int, fx, fy float64) {
		d := math.Inf(1)
		for k := range 3 {
			ax, ay := pts[k][0], pts[k][1]
			ex, ey := pts[(k+1)%3][0]-ax, pts[(k+1)%3][1]-ay
			n := math.Hypot(ex, ey)
			if n == 0 {
				n = 1
			}
			d = min(d, sign*(ex*(fy-ay)-ey*(fx-ax))/n)
		}
		cv.plot(px, py, c, clamp01(d+0.5))
	})
}

// kittyImage places cv at a cell, sent zlib-compressed in 4 KB chunks.
func kittyImage(id, col, row, cols, rows, z int, cv *Canvas) string {
	var z1 bytes.Buffer
	zw := zlib.NewWriter(&z1)
	zw.Write(cv.px)
	zw.Close()
	data := base64.StdEncoding.EncodeToString(z1.Bytes())
	var b strings.Builder
	fmt.Fprintf(&b, "\x1b[%d;%dH", row+1, col+1)
	for i := 0; i < len(data) || i == 0; i += 4096 {
		more := 0
		if i+4096 < len(data) {
			more = 1
		}
		ctl := ""
		if i == 0 {
			ctl = fmt.Sprintf("a=T,f=32,o=z,s=%d,v=%d,i=%d,c=%d,r=%d,C=1,z=%d,q=2,", cv.w, cv.h, id, cols, rows, z)
		}
		fmt.Fprintf(&b, "\x1b_G%sm=%d;%s\x1b\\", ctl, more, data[i:min(len(data), i+4096)])
	}
	return b.String()
}

func kittyDelete(id int) string { return fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id) }

// image is a picture the board wants on screen. sig changes whenever the
// picture would look different, so unchanged images are not sent again.
type image struct {
	id, col, row, cols, rows, z int
	sig                         string
	paint                       func() *Canvas
}

// gfx is what the board knows about the terminal's graphics.
type gfx struct {
	ok     bool // the terminal answered the kitty graphics query
	cw, ch int  // cell size in pixels
	colors map[string]RGBA
	shown  map[int]string // image id to the sig on screen
}

func newGfx() *gfx {
	return &gfx{
		colors: map[string]RGBA{
			"1": rgb(205, 49, 49), "2": rgb(13, 188, 121), "3": rgb(229, 229, 16), "4": rgb(36, 114, 200),
			"5": rgb(188, 63, 188), "6": rgb(17, 168, 205), "8": rgb(102, 102, 102),
			"fg": rgb(204, 204, 204), "bg": rgb(30, 30, 30),
		},
		shown: map[int]string{},
	}
}

func (g *gfx) on() bool { return g.ok && g.cw > 0 && g.ch > 0 }

func (g *gfx) sig() string {
	return fmt.Sprintf("%dx%d:%v%v%v%v%v%v%v%v%v", g.cw, g.ch, g.colors["1"], g.colors["2"], g.colors["3"],
		g.colors["4"], g.colors["5"], g.colors["6"], g.colors["8"], g.colors["fg"], g.colors["bg"])
}

func (g *gfx) color(key string) RGBA {
	if c, ok := g.colors[key]; ok {
		return c
	}
	return g.colors["fg"]
}
