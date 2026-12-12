// Command pixel-canvas renders a 60fps animated PixelCanvas (GraphicsAuto: Kitty -> Sixel -> HalfBlock)
// with a toggleable, draggable translucent Portal inspector overlay demonstrating automatic
// 4-piece native image occlusion and scrim tinting.
package main

import (
	"log"
	"math"
	"time"

	ui "github.com/nickheyer/matrix"
)

var modes = []ui.GraphicsMode{
	ui.GraphicsAuto,
	ui.GraphicsHalfBlock,
	ui.GraphicsQuadrant,
	ui.GraphicsSextant,
	ui.GraphicsBraille,
	ui.GraphicsASCII,
}

var PixelShowcase = ui.Component0(func(c *ui.Ctx) ui.Node {
	theme := ui.Use(c, ui.ThemeContext)
	app := ui.UseApp(c)
	ws := ui.UseWindowSize(c)

	frame, setFrame := ui.UseState(c, 0)
	modeIdx, setModeIdx := ui.UseState(c, 0)
	showOverlay, setShowOverlay := ui.UseState(c, true)
	paused, setPaused := ui.UseState(c, false)
	winPos, setWinPos := ui.UseState(c, [2]int{8, 4})
	dragOff, setDragOff := ui.UseState(c, [2]int{0, 0})

	ui.UseInterval(c, 16*time.Millisecond, func() {
		if !paused {
			setFrame(frame + 1)
		}
	})

	ui.UseKey(c, func(e *ui.KeyEvent) {
		switch {
		case e.Matches("q"), e.Matches("ctrl+c"), e.Key == ui.KeyEscape:
			app.Quit()
		case e.Key == ui.KeySpace:
			setShowOverlay(!showOverlay)
		case e.Matches("p"):
			setPaused(!paused)
		case e.Matches("m"):
			setModeIdx((modeIdx + 1) % len(modes))
		case e.Key == ui.KeyLeft:
			setWinPos([2]int{max(1, winPos[0]-2), winPos[1]})
		case e.Key == ui.KeyRight:
			setWinPos([2]int{min(max(1, ws.W-36), winPos[0]+2), winPos[1]})
		case e.Key == ui.KeyUp:
			setWinPos([2]int{winPos[0], max(2, winPos[1]-1)})
		case e.Key == ui.KeyDown:
			setWinPos([2]int{winPos[0], min(max(2, ws.H-10), winPos[1]+1)})
		}
	})

	t := float64(frame) * 0.045
	mode := modes[modeIdx]
	caps := app.Capabilities()

	var overlay ui.Node
	if showOverlay {
		overlay = ui.Portal(ui.PortalProps{ZIndex: 50},
			ui.Col(ui.Props{
				OnMouseDown: func(ev *ui.MouseEvent) {
					setDragOff([2]int{ev.X - winPos[0], ev.Y - winPos[1]})
				},
				OnMouseMove: func(ev *ui.MouseEvent) {
					if ev.Action == ui.MouseDrag {
						nx := max(1, min(max(1, ws.W-36), ev.X-dragOff[0]))
						ny := max(2, min(max(2, ws.H-9), ev.Y-dragOff[1]))
						setWinPos([2]int{nx, ny})
					}
				},
				Style: ui.Style{
					Position:    ui.PositionAbsolute,
					Left:        ui.Int(winPos[0]),
					Top:         ui.Int(winPos[1]),
					Width:       ui.Cells(36),
					BG:          theme.SurfaceOverlay,
					Border:      ui.BorderRounded,
					BorderColor: theme.Accent,
					BorderTitle: " Inspector Overlay (drag me) ",
					Padding:     ui.PadXY(2, 1),
					Shadow:      true,
					Layer:       true,
					MouseShape:  ui.MouseShapeMove,
				},
			},
				ui.Textf(ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}, "Mode: %s (m to cycle)", mode),
				ui.Textf(ui.Style{FG: theme.TextPrimary}, "Kitty=%v  Sixel=%v", caps.KittyGraphics, caps.Sixel),
				ui.Textf(ui.Style{FG: theme.TextSecondary}, "Frame #%d · Pos (%d, %d)", frame, winPos[0], winPos[1]),
				ui.Text("Native images auto-crop around", ui.Style{FG: theme.TextMuted}),
				ui.Text("this Portal card with 0 flicker.", ui.Style{FG: theme.TextMuted}),
			),
		)
	}

	return ui.Col(ui.Props{
		Style: ui.Style{Width: ui.Cells(ws.W), Height: ui.Cells(ws.H), BG: theme.Canvas},
	},
		ui.Row(ui.Props{
			Style: ui.Style{
				Height:         ui.Cells(1),
				BG:             theme.SurfaceElevated,
				Padding:        ui.PadXY(2, 0),
				JustifyContent: ui.JustifySpaceBetween,
			},
		},
			ui.Text("MATRIX PIXEL CANVAS", ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}),
			ui.Text("Space overlay · Arrows/Drag move · m mode · p pause · q quit", ui.Style{FG: theme.TextMuted}),
		),
		ui.PixelCanvas(mode, func(pb *ui.PixelBuffer) {
			w, h := pb.Width, pb.Height
			if w <= 0 || h <= 0 {
				return
			}
			// OKLCH plasma field (sampled on 2x2 blocks for crisp 60fps CPU budget).
			for y := 0; y < h; y += 2 {
				fy := float64(y) / float64(max(1, h))
				for x := 0; x < w; x += 2 {
					fx := float64(x) / float64(max(1, w))
					v := math.Sin(fx*6.0+t) + math.Cos(fy*5.0-t*0.8) + math.Sin((fx+fy)*4.5+t*0.6)
					hue := math.Mod(230+v*48+t*22, 360)
					if hue < 0 {
						hue += 360
					}
					light := 0.24 + 0.14*(0.5+0.5*math.Sin(v))
					col := ui.OKLCH(light, 0.11, hue)
					pb.FillRect(x, y, 2, 2, col)
				}
			}

			// Anti-aliased orbiting vector rings & nodes.
			cx, cy := float64(w)*0.5, float64(h)*0.5
			rx, ry := float64(w)*0.32, float64(h)*0.34
			pb.DrawCircle(int(cx), int(cy), int(min(rx, ry)*0.65), ui.RGBA(255, 255, 255, 90))

			var pts [5][2]float64
			for i := range pts {
				ang := t*1.1 + float64(i)*(2*math.Pi/5)
				pts[i] = [2]float64{
					cx + math.Cos(ang)*rx,
					cy + math.Sin(ang*1.3)*ry,
				}
			}
			for i := range pts {
				next := pts[(i+2)%len(pts)]
				pb.DrawLineAA(pts[i][0], pts[i][1], next[0], next[1], ui.OKLCH(0.82, 0.16, float64(i*72)))
			}
			for i, p := range pts {
				orb := ui.OKLCH(0.86, 0.18, math.Mod(float64(i*72)+t*40, 360))
				pb.FillCircle(int(p[0]), int(p[1]), max(2, min(w, h)/28), orb)
			}
		}, ui.Props{Style: ui.Style{FlexGrow: 1}}),
		overlay,
	)
})

func main() {
	if err := ui.Run(
		PixelShowcase(),
		ui.WithTitle("Matrix Pixel Canvas"),
		ui.WithFPS(60),
	); err != nil {
		log.Fatal(err)
	}
}
