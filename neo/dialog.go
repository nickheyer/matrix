package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// DialogProps configures a Portal-mounted modal [Dialog].
type DialogProps struct {
	Open                bool
	Title               string
	Width               style.Dimension
	Height              style.Dimension
	Placement           Placement
	Backdrop            *bool
	CloseOnOutsideClick *bool
	CloseOnEsc          *bool
	Closable            *bool

	Elevation int
	Glass     bool
	Tinted    bool
	Filled    bool
	Rounded   Radius
	Color     ColorRole
	Footer    matrix.Node
	TestID    string
	OnClose   func()
}

type dialogComponentProps struct {
	props    DialogProps
	children []matrix.Node
}

// Dialog renders a Portal-mounted morphonic modal dialog with backdrop, Escape &
// outside-click dismissal, close control, and focus trapping.
func Dialog(props DialogProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(dialogComponent, dialogComponentProps{
		props:    props,
		children: children,
	})
}

func dialogComponent(c *matrix.Ctx, dp dialogComponentProps) matrix.Node {
	th := UseTheme(c)
	// Reference NeoDialog: the backdrop fades in and out over quickDuration (200ms). The card
	// itself scales 1.05 -> 1 while fading (300ms); a 5% scale is below one cell, so the card
	// appears at once and only the backdrop is animated.
	mounted, level := usePresence(c, dp.props.Open, quickMotion, quickMotion)
	if !mounted {
		return nil
	}
	if !dp.props.Open {
		// What is left of a closing dialog is its fading backdrop, if it had one.
		if dp.props.Backdrop != nil && !*dp.props.Backdrop {
			return nil
		}
		return backdropOnly(th, level, 500)
	}
	return matrix.FC(dialogBodyComponent, overlayBodyProps[dialogComponentProps]{inner: dp, level: level})
}

func dialogBodyComponent(c *matrix.Ctx, bp overlayBodyProps[dialogComponentProps]) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	dp := bp.inner
	p := dp.props
	level := bp.level

	closeEsc := p.CloseOnEsc == nil || *p.CloseOnEsc
	closeOutside := p.CloseOnOutsideClick == nil || *p.CloseOnOutsideClick
	showBackdrop := p.Backdrop == nil || *p.Backdrop
	closable := p.Closable == nil || *p.Closable
	fallbackFocus := matrix.UseFocus(c, matrix.FocusOpts{AutoFocus: !closable})

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if closeEsc && ev.Key == term.KeyEscape {
			ev.StopPropagation()
			if p.OnClose != nil {
				p.OnClose()
			}
		}
	})

	w := p.Width
	if w.IsAuto() {
		w = style.Cells(min(56, max(24, win.W-6)))
	}
	elev := p.Elevation
	if elev == 0 {
		elev = 2 // nebu app dialogs (lib/ui/Dialog.svelte): filled, elevation 2
	}

	jc, ai := placementToFlex(p.Placement)
	bg := style.NoColor
	if showBackdrop {
		bg = fadedBackdrop(th, level)
	}

	// Reference NeoDialog/NeoConfirm: header, content and controls with no separators.
	card := Card(CardProps{
		Title:          p.Title,
		Closable:       closable,
		AutoFocusClose: closable,
		OnClose:        p.OnClose,
		Footer:         p.Footer,
		Elevation:      elev,
		Shadow:         true,
		Glass:          p.Glass,
		Tinted:         p.Tinted,
		Opaque:         p.Filled, // reference NeoDialog `filled`: opaque page-colour panel
		Rounded:        p.Rounded,
		Color:          p.Color,
		Width:          w,
		Height:         p.Height,
		MaxWidth:       max(20, win.W-4),
		TestID:         p.TestID,
	}, dp.children...)

	var wrapFocusID string
	if !closable {
		wrapFocusID = fallbackFocus.ID
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: 500, FocusTrap: true},
		overlayFocusReturn(),
		matrix.Box(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "backdrop"),
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             bg,
					JustifyContent: jc,
					AlignItems:     ai,
					Padding:        style.Pad(1),
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if closeOutside && p.OnClose != nil {
							p.OnClose()
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{
					FocusID:   wrapFocusID,
					Focusable: !closable,
					Handlers: matrix.EventHandlers{
						OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					},
				},
				card,
			),
		),
	)
}

// DialogConfirmProps configures a confirmation [DialogConfirm] modal.
type DialogConfirmProps struct {
	Open         bool
	Title        string
	Message      string
	ConfirmLabel string
	CancelLabel  string
	ConfirmColor ColorRole
	Destructive  bool
	Loading      bool
	Glass        bool
	Rounded      Radius
	TestID       string
	OnConfirm    func()
	OnCancel     func()
	OnClose      func()
}

// DialogConfirm renders a confirmation [Dialog] with Cancel and Confirm buttons. It opens and
// closes as Dialog does, backdrop fade included.
func DialogConfirm(props DialogConfirmProps) matrix.Node {
	return matrix.FC(dialogConfirmComponent, props)
}

func dialogConfirmComponent(c *matrix.Ctx, props DialogConfirmProps) matrix.Node {
	th := UseTheme(c)
	confirmLabel := props.ConfirmLabel
	if confirmLabel == "" {
		confirmLabel = "Confirm"
	}
	cancelLabel := props.CancelLabel
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	// Reference NeoConfirm: a flat error "Cancel" with the cancel icon and a flat success
	// "Confirm" with a trailing arrow.
	col := props.ConfirmColor
	if props.Destructive {
		col = ColorError
	} else if col == ColorDefault {
		col = ColorSuccess
	}

	onClose := props.OnClose
	if onClose == nil {
		onClose = props.OnCancel
	}
	onCancel := props.OnCancel
	if onCancel == nil {
		onCancel = props.OnClose
	}

	centerSelf := style.Style{AlignSelf: style.AlignCenter, HasAlignSelf: true}
	footer := matrix.Row(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Gap: 1, JustifyContent: style.JustifyEnd, AlignItems: style.AlignCenter, NoShrink: true}},
		Button(ButtonProps{
			Label:    cancelLabel,
			Icon:     IconGlyph(IconCancel),
			Flat:     true,
			Color:    ColorError,
			Disabled: props.Loading,
			Rounded:  props.Rounded,
			Style:    centerSelf,
			TestID:   testIDWithSuffix(props.TestID, "cancel"),
			OnClick:  onCancel,
		}),
		Button(ButtonProps{
			Label:   confirmLabel,
			Icon:    "›", // NeoArrowButton: right chevron after the label
			Reverse: true,
			Flat:    true,
			Color:   col,
			Loading: props.Loading,
			Rounded: props.Rounded,
			Style:   centerSelf,
			TestID:  testIDWithSuffix(props.TestID, "confirm"),
			OnClick: props.OnConfirm,
		}),
	)

	// The Dialog stays mounted while closed, so that it can play its exit.
	return Dialog(DialogProps{
		Open:    props.Open,
		Title:   props.Title,
		Glass:   props.Glass,
		Rounded: props.Rounded,
		Footer:  footer,
		TestID:  props.TestID,
		OnClose: onClose,
	}, matrix.Text(props.Message, style.Style{FG: th.Palette.FG.ToStyleColor(), TextWrap: style.WrapWord}))
}

// backdropOnly renders the fading backdrop left behind while a closed overlay finishes its exit.
// It takes no pointer events and holds no focus.
func backdropOnly(th ThemeHandle, level float64, z int) matrix.Node {
	return matrix.Portal(
		matrix.PortalProps{ZIndex: z},
		matrix.Box(matrix.HostProps{Style: style.Style{
			Width:         style.Pct(100),
			Height:        style.Pct(100),
			BG:            fadedBackdrop(th, level),
			PointerEvents: style.PointerNone,
		}}),
	)
}
