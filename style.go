package matrix

import "slices"

// TextAttr is a bitmask of character text attributes and underline decorations.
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

// Has reports whether all bits in flag are present in a.
func (a TextAttr) Has(flag TextAttr) bool {
	return a&flag == flag
}

// BorderKind selects the box-drawing glyph preset for a container border.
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

// BorderSides controls which edges of a container border are drawn.
// The zero value [BorderAll] draws all four sides whenever Border != [BorderNone].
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

type borderGlyphs struct {
	topLeft, top, topRight       rune
	left, right                  rune
	bottomLeft, bottom, botRight rune
}

func (b BorderKind) glyphs() borderGlyphs {
	switch b {
	case BorderRounded:
		return borderGlyphs{'╭', '─', '╮', '│', '│', '╰', '─', '╯'}
	case BorderSingle:
		return borderGlyphs{'┌', '─', '┐', '│', '│', '└', '─', '┘'}
	case BorderDouble:
		return borderGlyphs{'╔', '═', '╗', '║', '║', '╚', '═', '╝'}
	case BorderHeavy:
		return borderGlyphs{'┏', '━', '┓', '┃', '┃', '┗', '━', '┛'}
	case BorderDashed:
		return borderGlyphs{'┌', '┄', '┐', '┆', '┆', '└', '┄', '┘'}
	case BorderHalfBlock:
		return borderGlyphs{'▛', '▀', '▜', '▌', '▐', '▙', '▄', '▟'}
	case BorderHidden:
		return borderGlyphs{' ', ' ', ' ', ' ', ' ', ' ', ' ', ' '}
	default:
		return borderGlyphs{}
	}
}

type unitKind uint8

const (
	unitAuto unitKind = iota
	unitCells
	unitPercent
)

// Dimension represents an auto, fixed-cell, or percentage layout length.
type Dimension struct {
	value float64
	unit  unitKind
}

// Auto returns an intrinsic/automatic layout [Dimension] (the zero value).
func Auto() Dimension { return Dimension{unit: unitAuto} }

// Cells returns a fixed terminal-cell [Dimension].
func Cells(n int) Dimension { return Dimension{value: float64(n), unit: unitCells} }

// Pct returns a percentage [Dimension] in [0, 100] relative to the parent extent.
func Pct(p float64) Dimension { return Dimension{value: p, unit: unitPercent} }

// IsAuto reports whether d uses automatic intrinsic sizing.
func (d Dimension) IsAuto() bool { return d.unit == unitAuto }

// Resolve computes the concrete cell count given a parent extent, returning false for [Auto].
func (d Dimension) Resolve(parent int) (int, bool) {
	switch d.unit {
	case unitCells:
		return max(0, int(d.value)), true
	case unitPercent:
		if parent <= 0 {
			return 0, true
		}
		return max(0, int((d.value*float64(parent))/100.0)), true
	default:
		return 0, false
	}
}

// Edges represents top, right, bottom, and left spacing in terminal cells.
type Edges struct {
	Top, Right, Bottom, Left int
}

// Pad creates uniform spacing across all four sides.
func Pad(all int) Edges {
	return Edges{Top: all, Right: all, Bottom: all, Left: all}
}

// PadXY creates symmetric horizontal (x) and vertical (y) spacing.
func PadXY(x, y int) Edges {
	return Edges{Top: y, Right: x, Bottom: y, Left: x}
}

// PadTRBL creates explicit top, right, bottom, and left spacing.
func PadTRBL(t, r, b, l int) Edges {
	return Edges{Top: t, Right: r, Bottom: b, Left: l}
}

// Horizontal returns Left + Right.
func (e Edges) Horizontal() int { return e.Left + e.Right }

// Vertical returns Top + Bottom.
func (e Edges) Vertical() int { return e.Top + e.Bottom }

// Display selects the container layout algorithm (Flexbox by default, or 2D CSS Grid).
type Display uint8

// Display constants choose between Flexbox and 2D CSS Grid container layout.
const (
	DisplayFlex Display = iota
	DisplayGrid
)

// FlexDirection defines the main axis orientation of a flex container.
type FlexDirection uint8

// FlexDirection constants define the main axis orientation of a flex container.
const (
	FlexColumn FlexDirection = iota
	FlexRow
	FlexColumnReverse
	FlexRowReverse
)

// IsRow reports whether d lays items out horizontally.
func (d FlexDirection) IsRow() bool { return d == FlexRow || d == FlexRowReverse }

// IsReverse reports whether d orders items in reverse along the main axis.
func (d FlexDirection) IsReverse() bool { return d == FlexRowReverse || d == FlexColumnReverse }

// FlexWrap controls whether flex items wrap onto multiple lines.
type FlexWrap uint8

// FlexWrap constants control line wrapping for flex items.
const (
	NoWrap FlexWrap = iota
	Wrap
)

// JustifyContent aligns items along a flex container's main axis.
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

// AlignItems aligns items along the cross axis (or grid cell axis).
// The zero value [AlignAuto] inherits from the parent (or defaults to [AlignStretch] on containers).
type AlignItems uint8

// AlignItems constants align items along the cross axis (or grid cell axis).
const (
	AlignAuto AlignItems = iota
	AlignStretch
	AlignStart
	AlignCenter
	AlignEnd
)

// OrDefault returns def when a is [AlignAuto], otherwise a.
func (a AlignItems) OrDefault(def AlignItems) AlignItems {
	if a == AlignAuto {
		return def
	}
	return a
}

type trackKind uint8

const (
	trackKindAuto trackKind = iota
	trackKindCells
	trackKindPct
	trackKindFr
	trackKindMinMax
)

// GridTrack defines the sizing rule for a single CSS Grid column or row track.
type GridTrack struct {
	kind    trackKind
	value   float64
	minKind trackKind
	minVal  float64
	maxKind trackKind
	maxVal  float64
}

// TrackAuto creates an auto-sized CSS Grid track fitted to its content.
func TrackAuto() GridTrack {
	return GridTrack{kind: trackKindAuto}
}

// TrackCells creates a fixed n-cell CSS Grid track.
func TrackCells(n int) GridTrack {
	if n < 0 {
		n = 0
	}
	return GridTrack{kind: trackKindCells, value: float64(n)}
}

// TrackPct creates a percentage-sized CSS Grid track in [0, 100].
func TrackPct(p float64) GridTrack {
	if p < 0 {
		p = 0
	}
	return GridTrack{kind: trackKindPct, value: p}
}

// Fr creates a flexible fractional CSS Grid track (for example, Fr(1), Fr(2)).
func Fr(weight float64) GridTrack {
	if weight < 0 {
		weight = 0
	}
	return GridTrack{kind: trackKindFr, value: weight}
}

// MinMax creates a CSS Grid minmax(minTrack, maxTrack) track definition.
func MinMax(minTrack, maxTrack GridTrack) GridTrack {
	return GridTrack{
		kind:    trackKindMinMax,
		minKind: minTrack.kind,
		minVal:  minTrack.value,
		maxKind: maxTrack.kind,
		maxVal:  maxTrack.value,
	}
}

// Repeat repeats a track pattern count times, mirroring CSS Grid repeat(N, ...).
func Repeat(count int, tracks ...GridTrack) []GridTrack {
	if count <= 0 || len(tracks) == 0 {
		return nil
	}
	out := make([]GridTrack, 0, count*len(tracks))
	for range count {
		out = append(out, tracks...)
	}
	return out
}

// Tracks constructs a []GridTrack slice from variadic track arguments.
func Tracks(tracks ...GridTrack) []GridTrack {
	return tracks
}

// GridAutoFlow controls how auto-placed grid items fill rows and columns.
type GridAutoFlow uint8

// GridAutoFlow constants control automatic placement direction and dense packing.
const (
	GridFlowRow GridAutoFlow = iota
	GridFlowColumn
	GridFlowRowDense
	GridFlowColumnDense
)

// IsColumn reports whether auto-placement fills columns before rows.
func (f GridAutoFlow) IsColumn() bool {
	return f == GridFlowColumn || f == GridFlowColumnDense
}

// IsDense reports whether auto-placement backfills earlier holes in the occupancy grid.
func (f GridAutoFlow) IsDense() bool {
	return f == GridFlowRowDense || f == GridFlowColumnDense
}

func tracksEqual(a, b []GridTrack) bool {
	return slices.Equal(a, b)
}

// Position controls normal flow, absolute overlay, or scroll-pinned sticky positioning.
type Position uint8

// Position constants select normal flow, absolute overlay, or sticky positioning.
const (
	PositionRelative Position = iota
	PositionAbsolute
	PositionSticky
)

// Overflow controls container clipping and scrollport behavior.
type Overflow uint8

// Overflow constants control clipping and scroll container behavior.
const (
	OverflowVisible Overflow = iota
	OverflowHidden
	OverflowScroll
)

// MouseShape is the CSS cursor keyword the mouse pointer takes while over a node (OSC 22).
type MouseShape uint8

// MouseShape constants name pointer shapes after their CSS cursor keywords.
const (
	MouseShapeAuto MouseShape = iota
	MouseShapeDefault
	MouseShapePointer
	MouseShapeText
	MouseShapeCrosshair
	MouseShapeMove
	MouseShapeGrab
	MouseShapeGrabbing
	MouseShapeResizeEW
	MouseShapeResizeNS
	MouseShapeNotAllowed
	MouseShapeWait
	MouseShapeProgress
	MouseShapeHelp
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

// PointerEvents controls whether a node itself captures mouse hit-tests.
type PointerEvents uint8

// PointerEvents constants control whether a node captures mouse hit tests.
const (
	PointerAuto PointerEvents = iota
	PointerNone
)

// TextAlign controls horizontal line alignment for text elements and border titles.
type TextAlign uint8

// TextAlign constants control horizontal line alignment for text and border titles.
const (
	TextLeft TextAlign = iota
	TextCenter
	TextRight
)

// TextWrap controls how overflowing text is wrapped or truncated.
type TextWrap uint8

// TextWrap constants configure line wrapping and truncation behavior for text elements.
const (
	WrapWord TextWrap = iota
	WrapNone
	WrapChar
	WrapTruncate
)

// OptInt holds an optional integer offset without heap allocations.
type OptInt struct {
	Val int
	Set bool
}

// Int constructs a set [OptInt] holding v.
func Int(v int) OptInt { return OptInt{Val: v, Set: true} }

// Style specifies layout, spacing, border, color, and typography properties for a node.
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
	AlignSelf      AlignItems // AlignAuto inherits parent AlignItems
	FlexGrow       float64
	FlexShrink     float64 // 0 (unset) uses CSS default 1 unless NoShrink is true
	NoShrink       bool    // Forces flex-shrink: 0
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
	GridColumn          int
	GridRow             int
	ColSpan             int
	RowSpan             int
	JustifyItems        AlignItems // AlignAuto defaults to AlignStretch
	JustifySelf         AlignItems // AlignAuto inherits parent JustifyItems

	// Box model
	Padding Edges
	Margin  Edges

	// Positioning & Layering
	Position      Position
	Top           OptInt
	Right         OptInt
	Bottom        OptInt
	Left          OptInt
	ZIndex        int
	Overflow      Overflow
	PointerEvents PointerEvents
	MouseShape    MouseShape
	Layer         bool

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

// Equal performs an exact value comparison of two [Style] structs.
func (s Style) Equal(o Style) bool {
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
		s.Padding == o.Padding &&
		s.Margin == o.Margin &&
		s.Position == o.Position &&
		s.Top == o.Top &&
		s.Right == o.Right &&
		s.Bottom == o.Bottom &&
		s.Left == o.Left &&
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

// Merge returns s with every non-zero property of over laid on top.
func (s Style) Merge(over Style) Style {
	if !over.Width.IsAuto() {
		s.Width = over.Width
	}
	if !over.Height.IsAuto() {
		s.Height = over.Height
	}
	if over.MinWidth != 0 {
		s.MinWidth = over.MinWidth
	}
	if over.MaxWidth != 0 {
		s.MaxWidth = over.MaxWidth
	}
	if over.MinHeight != 0 {
		s.MinHeight = over.MinHeight
	}
	if over.MaxHeight != 0 {
		s.MaxHeight = over.MaxHeight
	}
	if over.Display != 0 {
		s.Display = over.Display
	}
	if over.FlexDirection != 0 {
		s.FlexDirection = over.FlexDirection
	}
	if over.FlexWrap != 0 {
		s.FlexWrap = over.FlexWrap
	}
	if over.JustifyContent != 0 {
		s.JustifyContent = over.JustifyContent
	}
	if over.AlignItems != AlignAuto {
		s.AlignItems = over.AlignItems
	}
	if over.AlignSelf != AlignAuto {
		s.AlignSelf = over.AlignSelf
	}
	if over.FlexGrow != 0 {
		s.FlexGrow = over.FlexGrow
	}
	if over.FlexShrink != 0 {
		s.FlexShrink = over.FlexShrink
	}
	if over.NoShrink {
		s.NoShrink = true
	}
	if !over.FlexBasis.IsAuto() {
		s.FlexBasis = over.FlexBasis
	}
	if over.Gap != 0 {
		s.Gap = over.Gap
	}
	if over.RowGap != 0 {
		s.RowGap = over.RowGap
	}
	if over.ColGap != 0 {
		s.ColGap = over.ColGap
	}
	if len(over.GridTemplateColumns) > 0 {
		s.GridTemplateColumns = over.GridTemplateColumns
	}
	if len(over.GridTemplateRows) > 0 {
		s.GridTemplateRows = over.GridTemplateRows
	}
	if over.GridAutoColumns != (GridTrack{}) {
		s.GridAutoColumns = over.GridAutoColumns
	}
	if over.GridAutoRows != (GridTrack{}) {
		s.GridAutoRows = over.GridAutoRows
	}
	if over.GridAutoFlow != 0 {
		s.GridAutoFlow = over.GridAutoFlow
	}
	if over.GridColumn != 0 {
		s.GridColumn = over.GridColumn
	}
	if over.GridRow != 0 {
		s.GridRow = over.GridRow
	}
	if over.ColSpan != 0 {
		s.ColSpan = over.ColSpan
	}
	if over.RowSpan != 0 {
		s.RowSpan = over.RowSpan
	}
	if over.JustifyItems != AlignAuto {
		s.JustifyItems = over.JustifyItems
	}
	if over.JustifySelf != AlignAuto {
		s.JustifySelf = over.JustifySelf
	}
	if over.Padding != (Edges{}) {
		s.Padding = over.Padding
	}
	if over.Margin != (Edges{}) {
		s.Margin = over.Margin
	}
	if over.Position != 0 {
		s.Position = over.Position
	}
	if over.Top.Set {
		s.Top = over.Top
	}
	if over.Right.Set {
		s.Right = over.Right
	}
	if over.Bottom.Set {
		s.Bottom = over.Bottom
	}
	if over.Left.Set {
		s.Left = over.Left
	}
	if over.ZIndex != 0 {
		s.ZIndex = over.ZIndex
	}
	if over.Overflow != 0 {
		s.Overflow = over.Overflow
	}
	if over.PointerEvents != 0 {
		s.PointerEvents = over.PointerEvents
	}
	if over.MouseShape != 0 {
		s.MouseShape = over.MouseShape
	}
	if over.Layer {
		s.Layer = true
	}
	if over.Border != 0 {
		s.Border = over.Border
	}
	if over.BorderSides != 0 {
		s.BorderSides = over.BorderSides
	}
	if over.BorderColor.IsSet() {
		s.BorderColor = over.BorderColor
	}
	if over.BorderTitle != "" {
		s.BorderTitle = over.BorderTitle
	}
	if over.BorderTitleAlign != 0 {
		s.BorderTitleAlign = over.BorderTitleAlign
	}
	if over.FG.IsSet() {
		s.FG = over.FG
	}
	if over.BG.IsSet() {
		s.BG = over.BG
	}
	if over.Attrs != 0 {
		s.Attrs = over.Attrs
	}
	if over.UnderlineColor.IsSet() {
		s.UnderlineColor = over.UnderlineColor
	}
	if over.GradientFrom.IsSet() {
		s.GradientFrom = over.GradientFrom
	}
	if over.GradientTo.IsSet() {
		s.GradientTo = over.GradientTo
	}
	if over.Shadow {
		s.Shadow = true
	}
	if over.ShadowColor.IsSet() {
		s.ShadowColor = over.ShadowColor
	}
	if over.TextAlign != 0 {
		s.TextAlign = over.TextAlign
	}
	if over.TextWrap != 0 {
		s.TextWrap = over.TextWrap
	}
	if over.LinkURL != "" {
		s.LinkURL = over.LinkURL
	}
	return s
}

func (s Style) effectiveShrink() float64 {
	if s.NoShrink {
		return 0
	}
	if s.FlexShrink > 0 {
		return s.FlexShrink
	}
	return 1
}

func (s Style) effectiveRowGap() int {
	if s.RowGap > 0 {
		return s.RowGap
	}
	return s.Gap
}

func (s Style) effectiveColGap() int {
	if s.ColGap > 0 {
		return s.ColGap
	}
	return s.Gap
}

func (s Style) borderInsets() Edges {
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
