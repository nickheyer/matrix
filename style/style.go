package style

// ColorProfile describes the terminal's supported color fidelity.
type ColorProfile uint8

// ColorProfile constants specify the terminal's supported color fidelity.
const (
	ProfileTrueColor ColorProfile = iota
	ProfileANSI256
	ProfileANSI16
	ProfileNone
)

// TextAttr is a bitmask of terminal character attributes.
type TextAttr uint16

// TextAttr flags configure character text attributes and underline styles.
const (
	AttrNone TextAttr = 0
	AttrBold TextAttr = 1 << iota
	AttrDim
	AttrItalic
	AttrUnderline
	AttrCurlyUnderline
	AttrDottedUnderline
	AttrDashedUnderline
	AttrBlink
	AttrReverse
	AttrStrikethrough
)

// Has reports whether all bits in flag are present.
func (a TextAttr) Has(flag TextAttr) bool {
	return a&flag == flag
}

// BorderKind selects the box-drawing glyph set for a container border.
type BorderKind uint8

// BorderKind constants select the box-drawing preset for container borders.
const (
	BorderNone BorderKind = iota
	BorderRounded
	BorderSingle
	BorderDouble
	BorderHeavy
	BorderDashed
	BorderHalfBlock
	BorderHidden
)

// BorderSides controls which edges of a border are drawn (default 0 means all when Border != BorderNone).
type BorderSides uint8

// BorderSides flags control which container edges render borders.
const (
	BorderAll    BorderSides = 0
	BorderTop    BorderSides = 1 << 0
	BorderRight  BorderSides = 1 << 1
	BorderBottom BorderSides = 1 << 2
	BorderLeft   BorderSides = 1 << 3
)

// HasTop reports whether the top border side is enabled.
func (s BorderSides) HasTop() bool { return s == 0 || s&BorderTop != 0 }

// HasRight reports whether the right border side is enabled.
func (s BorderSides) HasRight() bool { return s == 0 || s&BorderRight != 0 }

// HasBottom reports whether the bottom border side is enabled.
func (s BorderSides) HasBottom() bool { return s == 0 || s&BorderBottom != 0 }

// HasLeft reports whether the left border side is enabled.
func (s BorderSides) HasLeft() bool { return s == 0 || s&BorderLeft != 0 }

// BorderGlyphs holds the 8 box-drawing runes for a border preset.
type BorderGlyphs struct {
	TopLeft, Top, TopRight       rune
	Left, Right                  rune
	BottomLeft, Bottom, BotRight rune
}

// Glyphs returns the Unicode box-drawing runes for the border kind.
func (b BorderKind) Glyphs() BorderGlyphs {
	switch b {
	case BorderRounded:
		return BorderGlyphs{'╭', '─', '╮', '│', '│', '╰', '─', '╯'}
	case BorderSingle:
		return BorderGlyphs{'┌', '─', '┐', '│', '│', '└', '─', '┘'}
	case BorderDouble:
		return BorderGlyphs{'╔', '═', '╗', '║', '║', '╚', '═', '╝'}
	case BorderHeavy:
		return BorderGlyphs{'┏', '━', '┓', '┃', '┃', '┗', '━', '┛'}
	case BorderDashed:
		return BorderGlyphs{'┌', '┄', '┐', '┆', '┆', '└', '┄', '┘'}
	case BorderHalfBlock:
		return BorderGlyphs{'▛', '▀', '▜', '▌', '▐', '▙', '▄', '▟'}
	case BorderHidden:
		return BorderGlyphs{' ', ' ', ' ', ' ', ' ', ' ', ' ', ' '}
	default:
		return BorderGlyphs{}
	}
}

// UnitKind defines how a Dimension is measured.
type UnitKind uint8

// UnitKind constants identify whether a [Dimension] is auto, fixed cells, or percentage.
const (
	UnitAuto UnitKind = iota
	UnitCells
	UnitPercent
)

// Dimension represents an auto, fixed cell, or percentage length.
type Dimension struct {
	Value float64
	Unit  UnitKind
}

// Auto returns an auto-sized dimension.
func Auto() Dimension { return Dimension{Unit: UnitAuto} }

// Cells returns a fixed terminal-cell dimension.
func Cells(n int) Dimension { return Dimension{Value: float64(n), Unit: UnitCells} }

// Pct returns a percentage dimension (0..100).
func Pct(p float64) Dimension { return Dimension{Value: p, Unit: UnitPercent} }

// IsAuto reports whether the dimension is auto.
func (d Dimension) IsAuto() bool { return d.Unit == UnitAuto }

// Resolve computes the concrete cell count given a parent extent.
func (d Dimension) Resolve(parent int) (int, bool) {
	switch d.Unit {
	case UnitCells:
		v := int(d.Value)
		if v < 0 {
			v = 0
		}
		return v, true
	case UnitPercent:
		if parent <= 0 {
			return 0, true
		}
		v := int((d.Value * float64(parent)) / 100.0)
		if v < 0 {
			v = 0
		}
		return v, true
	default:
		return 0, false
	}
}

// Edges represents top/right/bottom/left spacing in terminal cells.
type Edges struct {
	Top, Right, Bottom, Left int
}

// Pad creates uniform spacing on all four sides.
func Pad(all int) Edges {
	return Edges{Top: all, Right: all, Bottom: all, Left: all}
}

// PadXY creates horizontal (x) and vertical (y) spacing.
func PadXY(x, y int) Edges {
	return Edges{Top: y, Right: x, Bottom: y, Left: x}
}

// PadTRBL creates explicit top, right, bottom, left spacing.
func PadTRBL(t, r, b, l int) Edges {
	return Edges{Top: t, Right: r, Bottom: b, Left: l}
}

// Horizontal returns Left + Right.
func (e Edges) Horizontal() int { return e.Left + e.Right }

// Vertical returns Top + Bottom.
func (e Edges) Vertical() int { return e.Top + e.Bottom }

// FlexDirection defines the main axis of a flex container.
type FlexDirection uint8

// FlexDirection constants define the main axis orientation of a flex container.
const (
	Column FlexDirection = iota
	Row
	ColumnReverse
	RowReverse
)

// IsRow reports whether the direction is horizontal.
func (d FlexDirection) IsRow() bool { return d == Row || d == RowReverse }

// IsReverse reports whether the items are ordered in reverse.
func (d FlexDirection) IsReverse() bool { return d == RowReverse || d == ColumnReverse }

// FlexWrap controls whether flex items wrap onto multiple lines.
type FlexWrap uint8

// FlexWrap constants control line wrapping for flex items.
const (
	NoWrap FlexWrap = iota
	Wrap
)

// JustifyContent aligns items along the main axis.
type JustifyContent uint8

// JustifyContent constants align items along a flex container's main axis.
const (
	JustifyStart JustifyContent = iota
	JustifyCenter
	JustifyEnd
	JustifySpaceBetween
	JustifySpaceAround
	JustifySpaceEvenly
)

// AlignItems aligns items along the cross axis.
type AlignItems uint8

// AlignItems constants align items along the cross axis (or grid cell axis).
const (
	AlignStretch AlignItems = iota
	AlignStart
	AlignCenter
	AlignEnd
)

// Position controls normal flow, absolute overlay, or scroll-pinned sticky positioning.
type Position uint8

// Position constants select normal flow, absolute overlay, or sticky positioning.
const (
	PositionRelative Position = iota
	PositionAbsolute
	PositionSticky
)

// Overflow controls clipping and scrolling of overflowing children.
type Overflow uint8

// Overflow constants control clipping and scroll container behavior.
const (
	OverflowVisible Overflow = iota
	OverflowHidden
	OverflowScroll
)

// MouseShape is the shape the mouse pointer takes while it is over a node, like the CSS cursor
// property: a hand over something that can be clicked, an I-beam over text that can be edited,
// arrows over a divider that can be dragged. Terminals that implement pointer shapes (OSC 22:
// kitty, Ghostty, foot, xterm) show it; everywhere else it has no effect.
type MouseShape uint8

// MouseShape constants name the pointer shapes after their CSS cursor keywords.
const (
	// MouseShapeAuto leaves the choice to the nearest ancestor that makes one. Where no ancestor
	// does, the terminal shows its own pointer.
	MouseShapeAuto       MouseShape = iota
	MouseShapeDefault               // The platform's arrow
	MouseShapePointer               // A hand: something that can be activated
	MouseShapeText                  // An I-beam: text that can be edited or selected
	MouseShapeCrosshair             // Precise selection
	MouseShapeMove                  // Something that can be moved
	MouseShapeGrab                  // Something that can be grabbed
	MouseShapeGrabbing              // Something that is being dragged
	MouseShapeResizeEW              // A divider that moves left and right
	MouseShapeResizeNS              // A divider that moves up and down
	MouseShapeNotAllowed            // The action is not available
	MouseShapeWait                  // The application is busy
	MouseShapeProgress              // Busy in the background; the interface still responds
	MouseShapeHelp                  // Help is available
)

var mouseShapeNames = [...]string{
	MouseShapeAuto:       "auto",
	MouseShapeDefault:    "default",
	MouseShapePointer:    "pointer",
	MouseShapeText:       "text",
	MouseShapeCrosshair:  "crosshair",
	MouseShapeMove:       "move",
	MouseShapeGrab:       "grab",
	MouseShapeGrabbing:   "grabbing",
	MouseShapeResizeEW:   "ew-resize",
	MouseShapeResizeNS:   "ns-resize",
	MouseShapeNotAllowed: "not-allowed",
	MouseShapeWait:       "wait",
	MouseShapeProgress:   "progress",
	MouseShapeHelp:       "help",
}

// String returns the CSS cursor keyword of the shape ("auto" for an unknown value).
func (m MouseShape) String() string {
	if int(m) < len(mouseShapeNames) {
		return mouseShapeNames[m]
	}
	return mouseShapeNames[MouseShapeAuto]
}

// PointerEvents controls whether a node itself captures mouse hit-tests (children can still receive events).
type PointerEvents uint8

// PointerEvents constants control whether a node captures mouse hit tests.
const (
	PointerAuto PointerEvents = iota
	PointerNone
)

// TextAlign controls horizontal alignment of text lines.
type TextAlign uint8

// TextAlign constants control horizontal line alignment for text and border titles.
const (
	TextLeft TextAlign = iota
	TextCenter
	TextRight
)

// TextWrap controls how overflowing text is wrapped or truncated.
// The zero value (WrapWord) wraps cleanly at word boundaries (matching CSS white-space: normal)
// so text is never silently lost off the edge of a container.
type TextWrap uint8

// TextWrap constants configure line wrapping and truncation behavior for text elements.
const (
	WrapWord TextWrap = iota
	WrapNone
	WrapChar
	WrapTruncate
)

// Style specifies layout, spacing, border, color, and typography properties for a VNode.
type Style struct {
	// Sizing
	Width     Dimension
	Height    Dimension
	MinWidth  int
	MaxWidth  int
	MinHeight int
	MaxHeight int

	// Layout mode
	Display Display

	// Flexbox container & item properties
	FlexDirection  FlexDirection
	FlexWrap       FlexWrap
	JustifyContent JustifyContent
	AlignItems     AlignItems
	AlignSelf      AlignItems // 0 (AlignStretch) inherits parent unless explicitly overridden via HasAlignSelf
	HasAlignSelf   bool
	FlexGrow       float64
	FlexShrink     float64 // 0 defaults to 1 if FlexShrinkSet is false; use NoShrink: true to disable shrinking
	NoShrink       bool
	FlexBasis      Dimension
	Gap            int
	RowGap         int
	ColGap         int

	// CSS Grid container & item properties
	GridTemplateColumns []GridTrack
	GridTemplateRows    []GridTrack
	GridAutoColumns     GridTrack
	GridAutoRows        GridTrack
	GridAutoFlow        GridAutoFlow
	GridColumn          int        // 1-based explicit start column (0 = auto)
	GridRow             int        // 1-based explicit start row (0 = auto)
	ColSpan             int        // Columns spanned (<=1 means 1)
	RowSpan             int        // Rows spanned (<=1 means 1)
	JustifyItems        AlignItems // Horizontal alignment inside grid cells (default AlignStretch)
	JustifySelf         AlignItems // Override parent JustifyItems when HasJustifySelf is true
	HasJustifySelf      bool

	// Box model
	Padding Edges
	Margin  Edges

	// Positioning & Layering
	Position      Position
	Top           *int
	Right         *int
	Bottom        *int
	Left          *int
	ZIndex        int
	Overflow      Overflow
	PointerEvents PointerEvents
	MouseShape    MouseShape // Shape of the mouse pointer over this node and its descendants
	Layer         bool       // Promote subtree to a composited offscreen term.Buffer for fast blitting

	// Visuals
	Border           BorderKind
	BorderSides      BorderSides
	BorderColor      Color
	BorderTitle      string
	BorderTitleAlign TextAlign
	FG               Color
	BG               Color
	Attrs            TextAttr
	UnderlineColor   Color
	GradientFrom     Color
	GradientTo       Color
	Shadow           bool
	ShadowColor      Color

	// Text formatting
	TextAlign TextAlign
	TextWrap  TextWrap
	LinkURL   string
}

// IntPtr is a small helper for setting Top/Right/Bottom/Left offsets in Style literals.
func IntPtr(v int) *int { return &v }

func intPtrEqual(a, b *int) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// Equal performs an exact, zero-allocation value comparison of two Style structs,
// comparing pointer offsets by dereferenced value and grid track slices by element equality.
func (s Style) Equal(o Style) bool {
	if !intPtrEqual(s.Top, o.Top) || !intPtrEqual(s.Right, o.Right) ||
		!intPtrEqual(s.Bottom, o.Bottom) || !intPtrEqual(s.Left, o.Left) {
		return false
	}
	if !tracksEqual(s.GridTemplateColumns, o.GridTemplateColumns) ||
		!tracksEqual(s.GridTemplateRows, o.GridTemplateRows) {
		return false
	}
	return s.Width == o.Width &&
		s.Height == o.Height &&
		s.MinWidth == o.MinWidth &&
		s.MaxWidth == o.MaxWidth &&
		s.MinHeight == o.MinHeight &&
		s.MaxHeight == o.MaxHeight &&
		s.Display == o.Display &&
		s.FlexDirection == o.FlexDirection &&
		s.FlexWrap == o.FlexWrap &&
		s.JustifyContent == o.JustifyContent &&
		s.AlignItems == o.AlignItems &&
		s.AlignSelf == o.AlignSelf &&
		s.HasAlignSelf == o.HasAlignSelf &&
		s.FlexGrow == o.FlexGrow &&
		s.FlexShrink == o.FlexShrink &&
		s.NoShrink == o.NoShrink &&
		s.FlexBasis == o.FlexBasis &&
		s.Gap == o.Gap &&
		s.RowGap == o.RowGap &&
		s.ColGap == o.ColGap &&
		s.GridAutoColumns == o.GridAutoColumns &&
		s.GridAutoRows == o.GridAutoRows &&
		s.GridAutoFlow == o.GridAutoFlow &&
		s.GridColumn == o.GridColumn &&
		s.GridRow == o.GridRow &&
		s.ColSpan == o.ColSpan &&
		s.RowSpan == o.RowSpan &&
		s.JustifyItems == o.JustifyItems &&
		s.JustifySelf == o.JustifySelf &&
		s.HasJustifySelf == o.HasJustifySelf &&
		s.Padding == o.Padding &&
		s.Margin == o.Margin &&
		s.Position == o.Position &&
		s.ZIndex == o.ZIndex &&
		s.Overflow == o.Overflow &&
		s.PointerEvents == o.PointerEvents &&
		s.MouseShape == o.MouseShape &&
		s.Layer == o.Layer &&
		s.Border == o.Border &&
		s.BorderSides == o.BorderSides &&
		s.BorderColor == o.BorderColor &&
		s.BorderTitle == o.BorderTitle &&
		s.BorderTitleAlign == o.BorderTitleAlign &&
		s.FG == o.FG &&
		s.BG == o.BG &&
		s.Attrs == o.Attrs &&
		s.UnderlineColor == o.UnderlineColor &&
		s.GradientFrom == o.GradientFrom &&
		s.GradientTo == o.GradientTo &&
		s.Shadow == o.Shadow &&
		s.ShadowColor == o.ShadowColor &&
		s.TextAlign == o.TextAlign &&
		s.TextWrap == o.TextWrap &&
		s.LinkURL == o.LinkURL
}

// EffectiveShrink returns the effective flex-shrink factor (CSS default is 1.0 unless NoShrink is set).
func (s Style) EffectiveShrink() float64 {
	if s.NoShrink {
		return 0
	}
	if s.FlexShrink > 0 {
		return s.FlexShrink
	}
	return 1
}

// EffectiveRowGap returns RowGap if non-zero, otherwise Gap.
func (s Style) EffectiveRowGap() int {
	if s.RowGap > 0 {
		return s.RowGap
	}
	return s.Gap
}

// EffectiveColGap returns ColGap if non-zero, otherwise Gap.
func (s Style) EffectiveColGap() int {
	if s.ColGap > 0 {
		return s.ColGap
	}
	return s.Gap
}

// BorderInsets returns the cell thickness occupied by borders on each edge.
func (s Style) BorderInsets() Edges {
	if s.Border == BorderNone {
		return Edges{}
	}
	var e Edges
	if s.BorderSides.HasTop() {
		e.Top = 1
	}
	if s.BorderSides.HasRight() {
		e.Right = 1
	}
	if s.BorderSides.HasBottom() {
		e.Bottom = 1
	}
	if s.BorderSides.HasLeft() {
		e.Left = 1
	}
	return e
}
