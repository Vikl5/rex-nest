package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/Vikl5/rex-nest/internal/trackers"
)

type bucket struct {
	key, label string
	palette    string // terminal palette entry for the kitty images
	style      Style
	bold       Style
}

var buckets = []bucket{
	{"done", "done", "2", sGreen, bGreen},
	{"test", "in test", "5", sMagenta, bMagenta},
	{"review", "in review", "6", sCyan, bCyan},
	{"progress", "in progress", "4", sBlue, bBlue},
	{"todo", "to do", "8", sMuted, sBold},
}

func bucketOf(key string) bucket {
	for _, b := range buckets {
		if b.key == key {
			return b
		}
	}
	return buckets[len(buckets)-1]
}

var toneGlyph = map[string]string{"you": "◆", "broken": "✗", "ready": "✓", "busy": "◐", "waiting": "◌", "idle": "·", "done": "✓", "review": "◉"}

func (b *board) bucketColor(key string) RGBA {
	if key == "todo" {
		return b.gfx.colors["fg"]
	}
	return b.gfx.color(bucketOf(key).palette)
}

// epics are the epics that have child tickets.
func (b *board) epics() []trackers.Epic {
	var out []trackers.Epic
	if b.data != nil {
		for _, e := range b.data.Epics {
			if len(e.Children) > 0 {
				out = append(out, e)
			}
		}
	}
	return out
}

func (b *board) currentEpic() *trackers.Epic {
	list := b.epics()
	for i := range list {
		if list[i].Key == b.epicKey {
			return &list[i]
		}
	}
	if len(list) > 0 {
		return &list[0]
	}
	return nil
}

// progressRow is an epic's progress: a kitty image bar when the terminal can
// show one, a text bar when it can't.
func (b *board) progressRow(e trackers.Epic, W, y int, images *[]image, index int) string {
	total := len(e.Children)
	counts := map[string]int{}
	for _, c := range e.Children {
		counts[c.Bucket]++
	}
	inner := W - 4
	labelW := min(46, inner*34/100)
	barW := max(16, min(56, inner*30/100))
	legend := []Seg{{fmt.Sprintf("%d/%d done", counts["done"], total), bGreen}}
	for _, bk := range buckets[1:] {
		if counts[bk.key] > 0 {
			legend = append(legend, Seg{"   ● ", bk.style}, Seg{fmt.Sprintf("%d %s", counts[bk.key], bk.label), sMuted})
		}
	}
	type part struct {
		bucket string
		n      int
	}
	var parts []part
	for _, bk := range buckets {
		if counts[bk.key] > 0 {
			parts = append(parts, part{bk.key, counts[bk.key]})
		}
	}
	var bar []Seg
	if b.gfx.on() {
		bar = []Seg{{strings.Repeat(" ", barW), ""}}
		g := b.gfx
		*images = append(*images, image{
			id: 100 + index, col: 2 + labelW + 2, row: y, cols: barW, rows: 1, z: -1,
			sig: fmt.Sprintf("%s:%d,%d,%d:%v", g.sig(), y, 2+labelW+2, barW, parts),
			paint: func() *Canvas {
				cv := newCanvas(float64(barW*g.cw), float64(g.ch))
				h := max(6, math.Round(float64(g.ch)*0.36))
				top := (float64(cv.h) - h) / 2
				gap := max(2, math.Round(float64(g.cw)*0.18))
				usable := float64(cv.w) - gap*float64(len(parts)-1)
				x := 0.0
				for i, p := range parts {
					w := float64(cv.w) - x
					if i < len(parts)-1 {
						w = max(h, math.Round(usable*float64(p.n)/float64(total)))
					}
					c := b.bucketColor(p.bucket)
					if p.bucket == "todo" {
						c = withAlpha(g.colors["fg"], 0.28)
					}
					cv.roundRect(x, top, w, h, h/2, &c, nil, 1)
					x += w + gap
				}
				return cv
			},
		})
	} else {
		used := 0
		for i, p := range parts {
			n := barW - used
			if i < len(parts)-1 {
				n = max(1, int(math.Round(float64(barW*p.n)/float64(total))))
			}
			used += n
			bar = append(bar, Seg{strings.Repeat("━", max(0, n)), bucketOf(p.bucket).style})
		}
	}
	return frameRaw(round, sMuted, fit([]Seg{{e.Key, sBold}, {"  ", ""}, {e.Title, sMuted}}, labelW)+"  "+fit(bar, barW)+"  "+
		fit(legend, inner-labelW-barW-4))
}

type node struct {
	key        string
	c          *trackers.Child
	x, y, w, h int
	compact    bool
}

type layout struct {
	nodes        []*node
	edges        [][2]string
	gx, gy       int
	gw, gh       int
	looseTop     int // -1 when every ticket is linked
	blocksOfNode map[string][]string
}

// layoutEpic places an epic's tickets in layers: each ticket one column to
// the right of the tickets that block it. Tickets with no links go below.
func layoutEpic(epic *trackers.Epic, W, top, height int) *layout {
	kids := epic.Children
	byKey := map[string]*trackers.Child{}
	blocks := map[string][]string{}
	for i := range kids {
		byKey[kids[i].Key] = &kids[i]
		blocks[kids[i].Key] = []string{}
	}
	for _, c := range kids {
		for _, b := range c.BlockedBy {
			if _, ok := blocks[b]; ok {
				blocks[b] = append(blocks[b], c.Key)
			}
		}
	}
	isLinked := func(c trackers.Child) bool { return len(c.BlockedBy) > 0 || len(blocks[c.Key]) > 0 }
	var linked, loose []*trackers.Child
	for i := range kids {
		if isLinked(kids[i]) {
			linked = append(linked, &kids[i])
		} else {
			loose = append(loose, &kids[i])
		}
	}

	layer := map[string]int{}
	var depth func(k string, seen map[string]bool) int
	depth = func(k string, seen map[string]bool) int {
		if d, ok := layer[k]; ok {
			return d
		}
		if seen[k] {
			return 0
		}
		seen[k] = true
		d := -1
		for _, b := range byKey[k].BlockedBy {
			d = max(d, depth(b, seen))
		}
		layer[k] = d + 1
		return d + 1
	}
	for _, c := range linked {
		depth(c.Key, map[string]bool{})
	}
	L := 0
	for _, d := range layer {
		L = max(L, d+1)
	}
	cols := make([][]string, L)
	for _, c := range linked {
		cols[layer[c.Key]] = append(cols[layer[c.Key]], c.Key)
	}

	// A few sweeps of the barycentre heuristic to untangle the edges.
	pos := map[string]float64{}
	index := func() {
		for _, col := range cols {
			for i, k := range col {
				pos[k] = float64(i)
			}
		}
	}
	index()
	mean := func(ks []string) (float64, bool) {
		if len(ks) == 0 {
			return 0, false
		}
		n := 0.0
		for _, k := range ks {
			n += pos[k]
		}
		return n / float64(len(ks)), true
	}
	for sweep := range 4 {
		order := make([]int, L)
		for i := range order {
			order[i] = i
		}
		if sweep%2 == 1 {
			slices.Reverse(order)
		}
		for _, li := range order {
			bary := func(k string) float64 {
				ks := byKey[k].BlockedBy
				if sweep%2 == 1 {
					ks = blocks[k]
				}
				if m, ok := mean(ks); ok {
					return m
				}
				return pos[k]
			}
			slices.SortStableFunc(cols[li], func(a, b string) int { return cmp.Compare(bary(a), bary(b)) })
			index()
		}
	}

	lay := &layout{looseTop: -1, blocksOfNode: blocks}
	gapX := 7
	nw := 0
	if L > 0 {
		nw = min(32, (W-4-(L-1)*gapX)/L)
		if nw < 18 {
			gapX = 4
			nw = max(12, (W-4-(L-1)*gapX)/L)
		}
	}
	const nh = 4
	rowsMax := 0
	for _, c := range cols {
		rowsMax = max(rowsMax, len(c))
	}
	looseH := 0
	if len(loose) > 0 {
		perRow := max(1, (W-2)/28)
		looseH = 2 + 3*((len(loose)+perRow-1)/perRow)
	}
	gapY := 0
	if rowsMax*(nh+1)-1+looseH+1 <= height {
		gapY = 1
	}
	graphW := L*nw + (L-1)*gapX
	graphH := 0
	if rowsMax > 0 {
		graphH = rowsMax*nh + (rowsMax-1)*gapY
	}
	gx := max(1, (W-graphW)/2)
	gy := top
	for li, col := range cols {
		colH := len(col)*nh + (len(col)-1)*gapY
		y0 := gy + (graphH-colH)/2
		for i, k := range col {
			lay.nodes = append(lay.nodes, &node{key: k, c: byKey[k], x: gx + li*(nw+gapX), y: y0 + i*(nh+gapY), w: nw, h: nh})
		}
	}
	at := map[string]bool{}
	for _, n := range lay.nodes {
		at[n.key] = true
	}
	for _, c := range linked {
		for _, b := range c.BlockedBy {
			if at[b] {
				lay.edges = append(lay.edges, [2]string{b, c.Key})
			}
		}
	}
	if len(loose) > 0 {
		lay.looseTop = gy + graphH
		if graphH > 0 {
			lay.looseTop++
		}
		perRow := max(1, min(len(loose), (W-2)/28))
		lw := min(40, (W-2-(perRow-1)*2)/perRow)
		lx := max(1, (W-(perRow*lw+(perRow-1)*2))/2)
		for i, c := range loose {
			lay.nodes = append(lay.nodes, &node{key: c.Key, c: c, x: lx + (i%perRow)*(lw+2), y: lay.looseTop + 1 + (i/perRow)*3, w: lw, h: 3, compact: true})
		}
	}
	lay.gx, lay.gy, lay.gw, lay.gh = gx, gy, graphW, graphH
	return lay
}

// grid is a screen area addressed by cell, for drawing boxes that overlap.
type grid struct {
	w, h  int
	cells [][]cell
}

type cell struct {
	ch    rune
	style Style
}

func newGrid(w, h int) *grid {
	g := &grid{w: w, h: h, cells: make([][]cell, h)}
	for y := range g.cells {
		g.cells[y] = make([]cell, w)
		for x := range g.cells[y] {
			g.cells[y][x] = cell{' ', ""}
		}
	}
	return g
}

// put writes segs from (x, y), at most maxW cells wide (-1 for the rest of the row).
func (g *grid) put(x, y int, segs []Seg, maxW int) {
	if maxW < 0 {
		maxW = g.w - x
	}
	if y < 0 || y >= g.h {
		return
	}
	cx := x
	for _, s := range segs {
		for _, ch := range lineBreaks.ReplaceAllString(s.Text, " ") {
			if cx >= x+maxW || cx >= g.w {
				return
			}
			if cx >= 0 {
				g.cells[y][cx] = cell{ch, s.Style}
			}
			cx++
		}
	}
}

func (g *grid) lines() []string {
	out := make([]string, g.h)
	for y, row := range g.cells {
		var b, run strings.Builder
		var style Style
		for _, c := range row {
			if c.style != style {
				b.WriteString(style.On(run.String()))
				run.Reset()
				style = c.style
			}
			run.WriteRune(c.ch)
		}
		b.WriteString(style.On(run.String()))
		out[y] = b.String()
	}
	return out
}

// graphView draws the current epic's dependency graph in W x height cells.
func (b *board) graphView(W, top, height int, images *[]image) []string {
	epic := b.currentEpic()
	gr := newGrid(W, height)
	if epic == nil {
		gr.put(2, 1, []Seg{{"No epic with child tickets among the active tickets.", sMuted}}, -1)
		return gr.lines()
	}
	epics := b.epics()
	many := len(epics) > 1
	titleW := W - 2
	if many {
		titleW = W - 22
	}
	gr.put(1, 0, []Seg{{"Dependencies  ", sBold}, {epic.Key, sBold}, {"  ", ""}, {epic.Title, sMuted}}, titleW)
	if many {
		i := slices.IndexFunc(epics, func(e trackers.Epic) bool { return e.Key == epic.Key })
		gr.put(W-20, 0, []Seg{{"e", sBold}, {fmt.Sprintf(" next epic (%d/%d)", i+1, len(epics)), sMuted}}, -1)
	}
	lay := layoutEpic(epic, W, 2, height-2)
	var cut, kept []*node
	for _, n := range lay.nodes {
		if n.y+n.h > height {
			cut = append(cut, n)
		} else {
			kept = append(kept, n)
		}
	}
	lay.nodes = kept
	at := map[string]*node{}
	for _, n := range lay.nodes {
		at[n.key] = n
	}
	lay.edges = slices.DeleteFunc(lay.edges, func(e [2]string) bool { return at[e[0]] == nil || at[e[1]] == nil })
	lay.gh = min(lay.gh, height-lay.gy)
	if len(cut) > 0 {
		var keys []string
		for _, n := range cut {
			keys = append(keys, n.key)
		}
		gr.put(1, height-1, []Seg{{fmt.Sprintf("↓ %d more; make the pane taller to see %s", len(cut), strings.Join(keys, ", ")), sMuted}}, -1)
	}
	if at[b.nodeKey] == nil {
		b.nodeKey = ""
		if len(lay.nodes) > 0 {
			b.nodeKey = lay.nodes[0].key
		}
	}
	sel := at[b.nodeKey]
	b.layout = lay
	if lay.looseTop >= 0 && lay.looseTop < height-1 {
		gr.put(1, lay.looseTop, []Seg{{"Not linked to other tickets", sMuted}}, -1)
	}

	g := b.gfx
	if g.on() && len(lay.edges) > 0 {
		var sigs []string
		for _, e := range lay.edges {
			sigs = append(sigs, e[0]+">"+e[1])
		}
		for _, n := range lay.nodes {
			sigs = append(sigs, fmt.Sprintf("%d,%d", n.x, n.y))
		}
		nodeKey := b.nodeKey
		*images = append(*images, image{
			id: 200, col: lay.gx, row: top + lay.gy, cols: lay.gw, rows: lay.gh, z: -2,
			sig:   fmt.Sprintf("%s:%d:%d,%d,%d,%d:%s:%s", g.sig(), top, lay.gx, lay.gy, lay.gw, lay.gh, strings.Join(sigs, ";"), nodeKey),
			paint: func() *Canvas { return b.paintEdges(lay, at, nodeKey) },
		})
	}

	for i, n := range lay.nodes {
		bk := bucketOf(n.c.Bucket)
		isSel := n.key == b.nodeKey
		related := sel != nil && (slices.Contains(sel.c.BlockedBy, n.key) || slices.Contains(n.c.BlockedBy, sel.key))
		var mark []Seg
		if t := b.ticketByKey(n.key); t != nil {
			glyph, ok := toneGlyph[t.Tone]
			if !ok {
				glyph = "·"
			}
			mark = []Seg{{" " + glyph, toneStyle[t.Tone][1]}}
		}
		innerW := n.w - 4
		if g.on() {
			n := n
			*images = append(*images, image{
				id: 300 + i, col: n.x, row: top + n.y, cols: n.w, rows: n.h, z: -1,
				sig: fmt.Sprintf("%s:%d:%s:%d,%d,%d,%d:%s:%v:%v", g.sig(), top, n.key, n.x, n.y, n.w, n.h, n.c.Bucket, isSel, related),
				paint: func() *Canvas {
					cv := newCanvas(float64(n.w*g.cw), float64(n.h*g.ch))
					c := b.bucketColor(n.c.Bucket)
					ix, iy := float64(g.cw)*0.4, float64(g.ch)*0.22
					todo := n.c.Bucket == "todo"
					fillA := pick(isSel, 0.26, pick(todo, 0.06, 0.13))
					strokeA := pick(isSel, 1, pick(related, 0.85, pick(todo, 0.35, 0.6)))
					width := max(1.5, float64(g.cw)*0.12)
					if isSel {
						width = max(3, float64(g.cw)*0.24)
					}
					fill, stroke := withAlpha(c, fillA), withAlpha(c, strokeA)
					cv.roundRect(ix, iy, float64(cv.w)-ix*2, float64(cv.h)-iy*2, float64(g.ch)*0.38, &fill, &stroke, width)
					return cv
				},
			})
		} else {
			bx, s := round, bk.style
			if isSel {
				bx, s = heavy, bk.bold
			}
			gr.put(n.x, n.y, []Seg{{bx.tl + strings.Repeat(bx.h, n.w-2) + bx.tr, s}}, -1)
			for r := 1; r < n.h-1; r++ {
				gr.put(n.x, n.y+r, []Seg{{bx.v, s}}, -1)
				gr.put(n.x+n.w-1, n.y+r, []Seg{{bx.v, s}}, -1)
			}
			gr.put(n.x, n.y+n.h-1, []Seg{{bx.bl + strings.Repeat(bx.h, n.w-2) + bx.br, s}}, -1)
		}
		if n.compact {
			gr.put(n.x+2, n.y+1, append(append([]Seg{{n.key, bk.bold}}, mark...), Seg{"  ", ""}, Seg{n.c.Title, sText}), innerW)
		} else {
			status := derefOr(n.c.Status, "")
			if !g.on() && len(n.c.BlockedBy) > 0 {
				status = status + " ⇠ " + strings.Join(n.c.BlockedBy, ", ")
			}
			head := append([]Seg{{n.key, bk.bold}}, mark...)
			statusW := min(width(status), innerW-segsWidth(head)-2)
			gr.put(n.x+2, n.y+1, head, innerW)
			if statusW > 3 {
				gr.put(n.x+2+innerW-statusW, n.y+1, []Seg{{status, sMuted}}, statusW)
			}
			titleStyle := sText
			if isSel {
				titleStyle = sBold
			}
			gr.put(n.x+2, n.y+2, []Seg{{n.c.Title, titleStyle}}, innerW)
		}
		b.hits = append(b.hits, hit{n.key, n.x, n.x + n.w - 1, top + n.y, top + n.y + n.h - 1})
	}
	return gr.lines()
}

// paintEdges draws the arrows between tickets as Bézier curves.
func (b *board) paintEdges(lay *layout, at map[string]*node, nodeKey string) *Canvas {
	g := b.gfx
	cw, ch := float64(g.cw), float64(g.ch)
	cv := newCanvas(float64(lay.gw)*cw, float64(lay.gh)*ch)
	ordered := slices.Clone(lay.edges)
	hot := func(e [2]string) bool { return e[0] == nodeKey || e[1] == nodeKey }
	slices.SortStableFunc(ordered, func(x, y [2]string) int { return cmp.Compare(boolInt(hot(x)), boolInt(hot(y))) })
	for _, e := range ordered {
		a, z := at[e[0]], at[e[1]]
		ax := float64(a.x+a.w-lay.gx)*cw - cw*0.35
		ay := (float64(a.y-lay.gy) + float64(a.h)/2) * ch
		bx := float64(z.x-lay.gx)*cw + cw*0.3
		by := (float64(z.y-lay.gy) + float64(z.h)/2) * ch
		al, aw := cw*0.95, ch*0.15
		ex := bx - al*0.8
		dx := max(cw*2, (ex-ax)*0.5)
		pts := make([][2]float64, 0, 33)
		for i := 0; i <= 32; i++ {
			t := float64(i) / 32
			u := 1 - t
			pts = append(pts, [2]float64{
				u*u*u*ax + 3*u*u*t*(ax+dx) + 3*u*t*t*(ex-dx) + t*t*t*ex,
				u*u*u*ay + 3*u*u*t*ay + 3*u*t*t*by + t*t*t*by,
			})
		}
		c, w := withAlpha(g.colors["fg"], 0.38), max(1.5, cw*0.13)
		if hot(e) {
			c, w = b.bucketColor(at[nodeKey].c.Bucket), max(2.5, cw*0.24)
		}
		cv.polyline(pts, w, c)
		cv.triangle([3][2]float64{{bx, by}, {bx - al, by - aw}, {bx - al, by + aw}}, c)
	}
	return cv
}

// pick is the ?: operator Go doesn't have.
func pick[T any](cond bool, yes, no T) T {
	if cond {
		return yes
	}
	return no
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func derefOr(p *string, fallback string) string {
	if p == nil {
		return fallback
	}
	return *p
}
