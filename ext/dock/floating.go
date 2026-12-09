package dock

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

type floatDragState struct {
	active      bool
	floatID     string
	startMouseX int
	startMouseY int
	startRect   term.Rect
}

type floatResizeState struct {
	active      bool
	floatID     string
	startMouseX int
	startMouseY int
	startW      int
	startH      int
}

type floatDockDragState struct {
	active  bool
	floatID string
	startX  int
	startY  int
	dragged bool
}

func floatingWindowBG(th *style.Theme) style.Color {
	bg := th.SurfaceOverlay
	if !bg.IsSet() || !bg.IsOpaque() {
		bg = style.RGB(31, 35, 53)
	}
	return bg
}

// renderFloatingWindow renders the chrome of floating window fw (frame, title bar, actions and
// resize handle) as an absolutely positioned box under the workspace root. Its body is an empty
// slot; the pane itself is rendered by renderPaneLayer right after the chrome. The window is
// shown at its Rect moved (and if need be shrunk) into the visible workspace area, so a window
// left outside after the terminal shrinks stays reachable; drags start from where it is shown.
func renderFloatingWindow(l Layout, fw FloatingWindow, maximized bool, th *style.Theme, rt *workspaceRuntime) matrix.Node {
	pane := l.Panes[fw.PaneID]
	active := l.ActivePaneID == fw.PaneID

	bg := floatingWindowBG(th)
	borderKind := th.BorderPreset
	if borderKind == style.BorderNone {
		borderKind = style.BorderRounded
	}
	borderColor := th.Border
	titleBG := th.SurfaceElevated
	titleFG := th.TextPrimary
	if active {
		borderColor = th.BorderFocused
		titleBG = th.AccentSubtle
		titleFG = th.Accent
	}

	floatID := fw.ID
	paneID := fw.PaneID
	title := paneDisplayLabel(pane)
	root := rt.slots.root
	disp := clampRectInto(fw.Rect, rt.area)

	body := matrix.Box(
		matrix.HostProps{
			OnLayout: func(r term.Rect) { rt.slots.report("f:"+floatID, r) },
			Style: style.Style{
				FlexGrow:  1,
				FlexBasis: style.Cells(0),
				Overflow:  style.OverflowHidden,
			},
		},
	).WithKey("float-body-" + floatID)

	if maximized {
		return matrix.Box(
			matrix.HostProps{
				TestID: "dock-float-" + floatID,
				Style: style.Style{
					Position:      style.PositionAbsolute,
					Left:          style.IntPtr(0),
					Top:           style.IntPtr(0),
					Width:         style.Pct(100),
					Height:        style.Pct(100),
					FlexDirection: style.Column,
					BG:            th.Canvas,
					Layer:         true,
					Overflow:      style.OverflowHidden,
				},
			},
			renderMaxBanner(th, pane, rt),
			body,
		)
	}

	var titleActions []matrix.Node
	titleActions = append(titleActions,
		matrix.Box(
			matrix.HostProps{
				TestID: "dock-float-min-" + floatID,
				Style:  style.Style{Height: style.Cells(1), NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return // the button acts on the left mouse button only
						}
						ev.StopPropagation()
						rt.emitLayout(rt.layoutRef.Current.MinimizeFloating(floatID))
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
					},
				},
			},
			matrix.Text("_", style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone, NoShrink: true}),
		),
		matrix.Box(
			matrix.HostProps{
				TestID: "dock-float-dock-" + floatID,
				Style:  style.Style{Height: style.Cells(1), NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return
						}
						ev.StopPropagation()
						rt.emitLayout(rt.layoutRef.Current.FocusFloating(floatID))
						rt.floatDockDragRef.Current = floatDockDragState{
							active:  true,
							floatID: floatID,
							startX:  ev.X,
							startY:  ev.Y,
						}
					},
					OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Action != term.MouseDrag {
							return
						}
						st := &rt.floatDockDragRef.Current
						if !st.active || st.floatID != floatID {
							return
						}
						ev.StopPropagation()
						if ev.X != st.startX || ev.Y != st.startY {
							st.dragged = true
						}
						if st.dragged {
							prev := rt.dropReg.ComputeDropTarget(ev.X, ev.Y, "")
							rt.dropPreviewRef.Current = prev
							rt.setDropPreview(prev)
						}
					},
					OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
						st := rt.floatDockDragRef.Current
						if !st.active || st.floatID != floatID {
							return
						}
						ev.StopPropagation()
						rt.floatDockDragRef.Current = floatDockDragState{}
						prev := rt.dropPreviewRef.Current
						rt.dropPreviewRef.Current = DropPreview{}
						rt.setDropPreview(DropPreview{})

						if st.dragged {
							if prev.Zone != ZoneNone || rt.layoutRef.Current.Root == nil {
								rt.emitLayout(rt.layoutRef.Current.DockFloating(floatID, prev.TargetGroupID, prev.Zone))
							}
							return
						}
						targetGrp := ""
						if grp := firstTabGroup(rt.layoutRef.Current.Root); grp != nil {
							targetGrp = grp.ID
						}
						rt.emitLayout(rt.layoutRef.Current.DockFloating(floatID, targetGrp, ZoneCenter))
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
					},
				},
			},
			matrix.Text("⊞", style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone, NoShrink: true}),
		),
	)

	if pane.Closable {
		titleActions = append(titleActions, matrix.Box(
			matrix.HostProps{
				TestID: "dock-float-close-" + floatID,
				Style:  style.Style{Height: style.Cells(1), NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return // the button acts on the left mouse button only
						}
						ev.StopPropagation()
						rt.emitLayout(rt.layoutRef.Current.ClosePane(paneID))
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
					},
				},
			},
			matrix.Text("×", style.Style{FG: th.Danger, TextWrap: style.WrapNone, NoShrink: true}),
		))
	}

	titlebar := matrix.Row(
		matrix.HostProps{
			TestID: "dock-float-title-" + floatID,
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             titleBG,
				Padding:        style.PadXY(1, 0),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Button != term.MouseLeft {
						return
					}
					ev.StopPropagation()
					rt.emitLayout(rt.layoutRef.Current.FocusFloating(floatID))
					rt.floatDragRef.Current = floatDragState{
						active:      true,
						floatID:     floatID,
						startMouseX: ev.X,
						startMouseY: ev.Y,
						startRect:   disp,
					}
				},
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Action != term.MouseDrag {
						return
					}
					st := rt.floatDragRef.Current
					if !st.active || st.floatID != floatID {
						return
					}
					ev.StopPropagation()
					moved := term.Rect{
						X: st.startRect.X + (ev.X - st.startMouseX),
						Y: st.startRect.Y + (ev.Y - st.startMouseY),
						W: st.startRect.W,
						H: st.startRect.H,
					}
					moved = clampRectInto(moved, rt.area)
					rt.emitLayout(rt.layoutRef.Current.MoveFloating(floatID, moved.X, moved.Y))

					var preview DropPreview
					if ev.Mod&(term.ModShift|term.ModAlt) != 0 {
						preview = rt.dropReg.ComputeDropTarget(ev.X, ev.Y, "")
					} else {
						preview = rt.dropReg.ComputeSnapDropTarget(ev.X, ev.Y)
					}
					rt.dropPreviewRef.Current = preview
					rt.setDropPreview(preview)
				},
				OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
					st := rt.floatDragRef.Current
					if !st.active || st.floatID != floatID {
						return
					}
					ev.StopPropagation()
					rt.floatDragRef.Current = floatDragState{}
					prev := rt.dropPreviewRef.Current
					rt.dropPreviewRef.Current = DropPreview{}
					rt.setDropPreview(DropPreview{})
					if prev.Zone != ZoneNone {
						rt.emitLayout(rt.layoutRef.Current.DockFloating(floatID, prev.TargetGroupID, prev.Zone))
					}
				},
			},
		},
		matrix.Text(title, style.Style{FG: titleFG, Attrs: style.AttrBold, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Cells(0)}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			titleActions...,
		),
	).WithKey("float-title-" + floatID)

	resizeHandle := matrix.Box(
		matrix.HostProps{
			TestID: "dock-float-resize-" + floatID,
			Style: style.Style{
				Width:    style.Cells(1),
				Height:   style.Cells(1),
				NoShrink: true,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Button != term.MouseLeft {
						return
					}
					ev.StopPropagation()
					rt.emitLayout(rt.layoutRef.Current.FocusFloating(floatID))
					rt.floatResizeRef.Current = floatResizeState{
						active:      true,
						floatID:     floatID,
						startMouseX: ev.X,
						startMouseY: ev.Y,
						startW:      disp.W,
						startH:      disp.H,
					}
				},
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Action != term.MouseDrag {
						return
					}
					st := rt.floatResizeRef.Current
					if !st.active || st.floatID != floatID {
						return
					}
					ev.StopPropagation()
					nw := max(fw.MinW, st.startW+(ev.X-st.startMouseX))
					nh := max(fw.MinH, st.startH+(ev.Y-st.startMouseY))
					if area := rt.area; area.W > 0 && area.H > 0 {
						nw = min(nw, max(fw.MinW, area.X+area.W-disp.X))
						nh = min(nh, max(fw.MinH, area.Y+area.H-disp.Y))
					}
					next := rt.layoutRef.Current
					if disp.X != fw.Rect.X || disp.Y != fw.Rect.Y {
						// Resizing a window shown pulled into the viewport keeps it where it is shown.
						next = next.MoveFloating(floatID, disp.X, disp.Y)
					}
					rt.emitLayout(next.ResizeFloating(floatID, nw, nh))
				},
				OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
					st := rt.floatResizeRef.Current
					if !st.active || st.floatID != floatID {
						return
					}
					ev.StopPropagation()
					rt.floatResizeRef.Current = floatResizeState{}
				},
			},
		},
		matrix.Text("◢", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
	)

	footer := matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				JustifyContent: style.JustifyEnd,
				NoShrink:       true,
			},
		},
		resizeHandle,
	).WithKey("float-footer-" + floatID)

	return matrix.Box(
		matrix.HostProps{
			TestID: "dock-float-" + floatID,
			Style: style.Style{
				Position:      style.PositionAbsolute,
				Left:          style.IntPtr(disp.X - root.X),
				Top:           style.IntPtr(disp.Y - root.Y),
				Width:         style.Cells(disp.W),
				Height:        style.Cells(disp.H),
				FlexDirection: style.Column,
				BG:            bg,
				Border:        borderKind,
				BorderColor:   borderColor,
				Shadow:        true,
				ShadowColor:   th.Shadow,
				Layer:         true,
				Overflow:      style.OverflowHidden,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					rt.ctl.focusPane(paneID)
				},
			},
		},
		titlebar,
		body,
		footer,
	)
}

// minTrayBarHeight is the height of the tray bar renderMinTrayBar renders.
const minTrayBarHeight = 1

// minTrayBarShown reports whether the tray bar is rendered for l: always when asked for, and
// otherwise while there is a minimized window to get back from it.
func minTrayBarShown(l Layout, showMinBar bool) bool {
	if showMinBar {
		return true
	}
	for _, fw := range l.Floating {
		if fw.Minimized {
			return true
		}
	}
	return false
}

func renderMinTrayBar(l Layout, showMinBar bool, th *style.Theme, rt *workspaceRuntime) matrix.Node {
	if !minTrayBarShown(l, showMinBar) {
		return nil
	}
	var minimized []FloatingWindow
	for _, fw := range l.Floating {
		if fw.Minimized {
			minimized = append(minimized, fw)
		}
	}

	items := make([]matrix.Node, 0, len(minimized)+2)
	items = append(items, matrix.Text("⊟", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}))

	for _, fw := range minimized {
		fid := fw.ID
		pane := l.Panes[fw.PaneID]
		lbl := "⧉ " + paneDisplayLabel(pane)
		items = append(items, matrix.Box(
			matrix.HostProps{
				TestID: "dock-min-item-" + fid,
				Style: style.Style{
					BG:       th.AccentSubtle,
					Padding:  style.PadXY(1, 0),
					Height:   style.Cells(1),
					NoShrink: true,
				},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return // the button acts on the left mouse button only
						}
						ev.StopPropagation()
						rt.emitLayout(rt.layoutRef.Current.RestoreFloating(fid))
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
					},
				},
			},
			matrix.Text(lbl, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		).WithKey("min-"+fid))
	}

	if len(minimized) == 0 {
		items = append(items, matrix.Text("Tray empty", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}))
	}

	return matrix.Row(
		matrix.HostProps{
			TestID: "dock-min-bar",
			Style: style.Style{
				Height:   style.Cells(minTrayBarHeight),
				BG:       th.SurfaceElevated,
				Padding:  style.PadXY(1, 0),
				Gap:      1,
				NoShrink: true,
			},
		},
		items...,
	)
}

func renderDragPreviewPortal(th *style.Theme, preview DropPreview, tearOffRect term.Rect) matrix.Node {
	if preview.Zone != ZoneNone && !preview.Rect.Empty() {
		r := preview.Rect
		label := dropZoneDisplayLabel(preview.Zone)
		return matrix.Portal(
			matrix.PortalProps{ZIndex: 900},
			matrix.Box(
				matrix.HostProps{
					TestID: "dock-drop-preview",
					Style: style.Style{
						Position:       style.PositionAbsolute,
						Left:           style.IntPtr(r.X),
						Top:            style.IntPtr(r.Y),
						Width:          style.Cells(r.W),
						Height:         style.Cells(r.H),
						BG:             style.RGBA(122, 162, 247, 70),
						Border:         style.BorderHeavy,
						BorderColor:    th.Accent,
						PointerEvents:  style.PointerNone,
						Overflow:       style.OverflowHidden,
						JustifyContent: style.JustifyCenter,
						AlignItems:     style.AlignCenter,
					},
				},
				matrix.Text(label, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
			),
		).WithKey("dock-drop-preview-portal")
	}

	if !tearOffRect.Empty() {
		r := tearOffRect
		return matrix.Portal(
			matrix.PortalProps{ZIndex: 900},
			matrix.Box(
				matrix.HostProps{
					TestID: "dock-tearoff-preview",
					Style: style.Style{
						Position:       style.PositionAbsolute,
						Left:           style.IntPtr(r.X),
						Top:            style.IntPtr(r.Y),
						Width:          style.Cells(r.W),
						Height:         style.Cells(r.H),
						BG:             style.RGBA(187, 154, 247, 70),
						Border:         style.BorderDashed,
						BorderColor:    th.Secondary,
						PointerEvents:  style.PointerNone,
						Overflow:       style.OverflowHidden,
						JustifyContent: style.JustifyCenter,
						AlignItems:     style.AlignCenter,
					},
				},
				matrix.Text("Float", style.Style{FG: th.Secondary, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
			),
		).WithKey("dock-tearoff-preview-portal")
	}

	return nil
}

func dropZoneDisplayLabel(zone DropZone) string {
	switch zone {
	case ZoneLeft:
		return "Dock Left"
	case ZoneRight:
		return "Dock Right"
	case ZoneTop:
		return "Dock Top"
	case ZoneBottom:
		return "Dock Bottom"
	case ZoneCenter:
		return "Add Tab"
	default:
		return ""
	}
}
