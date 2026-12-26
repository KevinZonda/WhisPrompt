package main

// Touchpad visualization panel for whismon.
//
// DG-01 touch data never crosses the vendor interface — it goes through the
// standard HID mouse collection, so the rawinput hook is the only window.
// X/Y are RELATIVE finger displacement; we accumulate them into a moving dot
// with a fading trail. Button bits and wheel flashes come from the same hook.

import (
	"fmt"
	"time"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

const (
	trailLen   = 48
	trailScale = 0.35 // device units -> panel px
)

// rawinput usButtonFlags bits
const (
	riLeftDown   = 0x0001
	riLeftUp     = 0x0002
	riRightDown  = 0x0004
	riRightUp    = 0x0008
	riMiddleDown = 0x0010
	riMiddleUp   = 0x0020
)

type trailPoint struct{ x, y float64 }

type touchPanel struct {
	widget **walk.CustomWidget

	lastPaint time.Time
	font      *walk.Font

	// state — UI thread only (rawinput subclass and paint both run there)
	x, y     float64
	trail    []trailPoint
	left     bool
	right    bool
	middle   bool
	lastDX   int32
	lastDY   int32
	totalX   int64
	totalY   int64
	events   uint64
	wheelDir string // last wheel direction flash
	wheelCnt int

}

func newTouchPanel() *touchPanel {
	tp := &touchPanel{x: 100, y: 70}
	tp.widget = new(*walk.CustomWidget) // declarative AssignTo needs a real **T cell
	return tp
}

func (tp *touchPanel) onMouseEvent(ev rawMouseEvent) {
	if !ev.IsDG01 {
		return
	}
	if ev.ButtonFlags&riLeftDown != 0 {
		tp.left = true
	}
	if ev.ButtonFlags&riLeftUp != 0 {
		tp.left = false
	}
	if ev.ButtonFlags&riRightDown != 0 {
		tp.right = true
	}
	if ev.ButtonFlags&riRightUp != 0 {
		tp.right = false
	}
	if ev.ButtonFlags&riMiddleDown != 0 {
		tp.middle = true
	}
	if ev.ButtonFlags&riMiddleUp != 0 {
		tp.middle = false
	}
	if ev.LastX != 0 || ev.LastY != 0 {
		tp.events++
		tp.lastDX = ev.LastX
		tp.lastDY = ev.LastY
		tp.totalX += int64(abs32(ev.LastX))
		tp.totalY += int64(abs32(ev.LastY))
		tp.x += float64(ev.LastX) * trailScale
		tp.y += float64(ev.LastY) * trailScale
		tp.trail = append(tp.trail, trailPoint{tp.x, tp.y})
		if len(tp.trail) > trailLen {
			tp.trail = tp.trail[len(tp.trail)-trailLen:]
		}
	}
	tp.invalidate()
}

func (tp *touchPanel) onWheel(dir string) {
	tp.wheelDir = dir
	tp.wheelCnt++
	tp.invalidate()
}

// invalidate repaints at most ~15Hz; raw input events can arrive far faster
// and each repaint used to cascade a whole-window relayout through the stats label.
func (tp *touchPanel) invalidate() {
	if tp.widget == nil || *tp.widget == nil {
		return
	}
	if time.Since(tp.lastPaint) < 66*time.Millisecond {
		return
	}
	tp.lastPaint = time.Now()
	_ = (*tp.widget).Invalidate()
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func (tp *touchPanel) paint(canvas *walk.Canvas, updateBounds walk.Rectangle) error {
	w := tp.widget
	if w == nil || *w == nil {
		return nil
	}
	bounds := (*w).ClientBoundsPixels()

	// wrap unbounded accumulated position into the drawable area
	iw, ih := float64(bounds.Width-16), float64(bounds.Height-16)
	if iw > 0 && ih > 0 {
		for tp.x < 0 {
			tp.x += iw
		}
		for tp.y < 0 {
			tp.y += ih
		}
		tp.x = modf(tp.x, iw)
		tp.y = modf(tp.y, ih)
	}

	white, err := walk.NewSolidColorBrush(walk.RGB(255, 255, 255))
	if err != nil {
		return err
	}
	defer white.Dispose()
	if err := canvas.FillRectangle(white, bounds); err != nil {
		return err
	}

	framePen, err := walk.NewCosmeticPen(walk.PenSolid, walk.RGB(150, 150, 150))
	if err != nil {
		return err
	}
	defer framePen.Dispose()
	inner := walk.Rectangle{X: 4, Y: 4, Width: bounds.Width - 8, Height: bounds.Height - 8}
	if err := canvas.DrawRectangle(framePen, inner); err != nil {
		return err
	}

	// fading trail, oldest first
	for i, p := range tp.trail {
		age := float64(i+1) / float64(len(tp.trail)) // 0..1, newest ~1
		shade := uint8(220 - int(160*age))
		b, err := walk.NewSolidColorBrush(walk.RGB(shade, shade, 255-shade/2))
		if err != nil {
			continue
		}
		r := walk.Rectangle{
			X: int(p.x) - 3 + 4, Y: int(p.y) - 3 + 4, Width: 6, Height: 6,
		}
		_ = canvas.FillEllipse(b, r)
		b.Dispose()
	}

	// stats line inside the canvas — never perturbs layout
	if tp.font == nil {
		tp.font, _ = walk.NewFont("Consolas", 9, 0)
	}
	if tp.font != nil {
		stats := fmt.Sprintf("dx=%d dy=%d ev=%d |x|=%d |y|=%d  L=%v M=%v R=%v  wheel %s x%d",
			tp.lastDX, tp.lastDY, tp.events, tp.totalX, tp.totalY,
			tp.left, tp.middle, tp.right, orDash(tp.wheelDir), tp.wheelCnt)
		if tp.events == 0 {
			stats = "no touch data yet — move a finger on the pad"
		}
		_ = canvas.DrawText(stats, tp.font, walk.RGB(60, 60, 60),
			walk.Rectangle{X: 8, Y: 6, Width: bounds.Width - 16, Height: 18}, walk.TextSingleLine|walk.TextEndEllipsis)
	}

	// current dot: green when untouched, red while any touch button held
	dotColor := walk.RGB(40, 160, 80)
	if tp.left || tp.middle || tp.right {
		dotColor = walk.RGB(220, 60, 60)
	}
	dot, err := walk.NewSolidColorBrush(dotColor)
	if err != nil {
		return err
	}
	defer dot.Dispose()
	dotR := walk.Rectangle{X: int(tp.x) - 6 + 4, Y: int(tp.y) - 6 + 4, Width: 12, Height: 12}
	if err := canvas.FillEllipse(dot, dotR); err != nil {
		return err
	}

	return nil
}

func modf(v, m float64) float64 {
	for v >= m {
		v -= m
	}
	return v
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// widgetDef builds the declarative widget for the main window layout.
func (tp *touchPanel) widgetDef() Widget {
	return Composite{
		Layout: HBox{MarginsZero: false},
		Children: []Widget{
			CustomWidget{
				AssignTo:      tp.widget,
				ClearsBackground: true,
				Paint:         tp.paint,
				MinSize:       Size{Width: 200, Height: 150},
				DoubleBuffering: true,
			},
		},
	}
}
