package neo

import (
	"strings"
	"time"
	"unicode"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// TextProps configures a theme-aware [Text] node whose foreground automatically
// adapts to the active Neo OKLCH Light/Dark palette.
type TextProps struct {
	Content   string
	Color     ColorRole
	Secondary bool
	Highlight bool
	Bold      bool
	Dim       bool
	Style     style.Style
	TestID    string
}

// Text renders theme-aware text styled with the active Neo OKLCH palette so
// light and dark mode contrast stays crisp without manually passing FG styles.
func Text(props TextProps) matrix.Node {
	return matrix.FC(neoTextComponent, props)
}

func neoTextComponent(c *matrix.Ctx, p TextProps) matrix.Node {
	th := UseTheme(c)
	st := p.Style
	if !st.FG.IsSet() {
		switch {
		case p.Color != ColorDefault:
			st.FG = th.Palette.RoleColor(p.Color).ToStyleColor()
		case p.Highlight:
			st.FG = th.Palette.FGHighlight.ToStyleColor()
		case p.Secondary:
			st.FG = th.Palette.FGSecondary.ToStyleColor()
		default:
			st.FG = th.Palette.FG.ToStyleColor()
		}
	}
	if p.Bold {
		st.Attrs |= style.AttrBold
	}
	if p.Dim {
		st.Attrs |= style.AttrDim
	}
	return matrix.TextProps(p.Content, matrix.HostProps{
		TestID: p.TestID,
		Style:  st,
	})
}

// TypewriterMode selects write, delete, or continuous write-then-delete looping.
type TypewriterMode uint8

// TypewriterMode constants select the typewriter animation direction.
const (
	TypewriterWrite TypewriterMode = iota
	TypewriterDelete
	TypewriterLoop
)

// TypewriterProps configures a deterministic Clock-driven [Typewriter] display.
type TypewriterProps struct {
	Lines         []string
	Mode          TypewriterMode
	Speed         time.Duration
	DeleteSpeed   time.Duration
	PauseDuration time.Duration
	Iterations    int  // times the lines play before OnComplete (0 = once)
	Infinite      bool // play forever, ignoring Iterations
	Caret         *bool
	CaretChar     string
	Color         ColorRole
	Style         style.Style
	TestID        string
	OnType        func(line int, text string)
	OnComplete    func()
}

type twPhase uint8

const (
	twWrite twPhase = iota
	twPause
	twDelete
	twDone
)

type twState struct {
	phase      twPhase
	lineIdx    int
	charIdx    int
	iter       int
	pauseTicks int
	completed  bool
}

// Typewriter renders deterministically animated typing, deleting, and looping text
// driven via [matrix.UseInterval] and the runtime [matrix.Clock].
func Typewriter(props TypewriterProps) matrix.Node {
	return matrix.FC(typewriterComponent, props)
}

// typewriterComponent shows nothing while there are no lines. The animation is a component of
// its own, so that it runs the same hooks on every render and lines given after none play from
// the start, as on mount.
func typewriterComponent(_ *matrix.Ctx, p TypewriterProps) matrix.Node {
	if len(p.Lines) == 0 {
		return matrix.Text("", p.Style)
	}
	return matrix.FC(typewriterLinesComponent, p)
}

func typewriterLinesComponent(c *matrix.Ctx, p TypewriterProps) matrix.Node {
	th := UseTheme(c)

	// Reference typewriter.utils.ts defaults: write 120ms, delete 80ms per character; loop
	// mode deletes right after writing unless a pause is configured.
	speed := p.Speed
	if speed <= 0 {
		speed = 120 * time.Millisecond
	}
	delSpeed := p.DeleteSpeed
	if delSpeed <= 0 {
		delSpeed = 80 * time.Millisecond
	}
	pauseDur := max(0, p.PauseDuration)
	maxIters := p.Iterations
	if maxIters <= 0 && !p.Infinite {
		maxIters = 1
	}

	initChars := 0
	initPhase := twWrite
	if p.Mode == TypewriterDelete {
		initPhase = twDelete
		initChars = len([]rune(p.Lines[0]))
	}
	st, setSt := matrix.UseState(c, twState{phase: initPhase, charIdx: initChars})

	tickDur := speed
	if st.phase == twDelete {
		tickDur = delSpeed
	}
	if st.phase == twDone {
		tickDur = 0
	}

	matrix.UseInterval(c, tickDur, func() {
		setSt(advanceTypewriter(st, p.Lines, p.Mode, maxIters, p.Infinite, pauseDur, speed, p.OnType, p.OnComplete))
	})

	lineRunes := []rune(p.Lines[min(st.lineIdx, len(p.Lines)-1)])
	shownCount := max(0, min(len(lineRunes), st.charIdx))
	shown := string(lineRunes[:shownCount])
	// Reference caret: a 0.05ch currentcolor bar that blinks (1s step-end) while the
	// typewriter rests. Here it blinks during pauses and stays lit once done, so a finished
	// typewriter emits no frames.
	showCaret := p.Caret == nil || *p.Caret
	caretChar := p.CaretChar
	if caretChar == "" {
		caretChar = "▏"
	}
	if showCaret {
		lit := true
		if st.phase == twPause {
			elapsed := time.Duration(max(0, int(pauseDur/speed)-st.pauseTicks)) * speed
			lit = (elapsed/(500*time.Millisecond))%2 == 0
		}
		if lit {
			shown += caretChar
		} else {
			shown += " "
		}
	}

	textSt := p.Style
	if !textSt.FG.IsSet() {
		if p.Color != ColorDefault {
			textSt.FG = th.Palette.RoleColor(p.Color).ToStyleColor()
		} else {
			textSt.FG = th.Palette.FG.ToStyleColor()
		}
	}
	return matrix.TextProps(shown, matrix.HostProps{
		TestID: p.TestID,
		Style:  textSt,
	})
}

func advanceTypewriter(
	st twState,
	lines []string,
	mode TypewriterMode,
	maxIters int,
	infinite bool,
	pauseDur, speed time.Duration,
	onType func(int, string),
	onComplete func(),
) twState {
	if st.phase == twDone || len(lines) == 0 {
		return st
	}
	// Lines may have been replaced by shorter ones since the last tick.
	st.lineIdx = min(st.lineIdx, len(lines)-1)
	runes := []rune(lines[st.lineIdx])
	st.charIdx = min(st.charIdx, len(runes))

	nextLineOrIter := func(cur twState) twState {
		if cur.lineIdx+1 < len(lines) {
			cur.lineIdx++
			if mode == TypewriterDelete {
				cur.phase = twDelete
				cur.charIdx = len([]rune(lines[cur.lineIdx]))
			} else {
				cur.phase = twWrite
				cur.charIdx = 0
			}
			return cur
		}
		cur.iter++
		if !infinite && cur.iter >= maxIters {
			cur.phase = twDone
			if !cur.completed {
				cur.completed = true
				if onComplete != nil {
					onComplete()
				}
			}
			return cur
		}
		cur.lineIdx = 0
		if mode == TypewriterDelete {
			cur.phase = twDelete
			cur.charIdx = len([]rune(lines[0]))
		} else {
			cur.phase = twWrite
			cur.charIdx = 0
		}
		return cur
	}

	switch st.phase {
	case twWrite:
		if st.charIdx < len(runes) {
			st.charIdx++
			if onType != nil {
				onType(st.lineIdx, string(runes[:st.charIdx]))
			}
			return st
		}
		if mode == TypewriterLoop {
			if pauseDur <= 0 {
				st.phase = twDelete
				return st
			}
			st.phase = twPause
			st.pauseTicks = max(1, int(pauseDur/speed))
			return st
		}
		return nextLineOrIter(st)

	case twPause:
		st.pauseTicks--
		if st.pauseTicks <= 0 {
			st.phase = twDelete
		}
		return st

	case twDelete:
		if st.charIdx > 0 {
			st.charIdx--
			if onType != nil {
				onType(st.lineIdx, string(runes[:st.charIdx]))
			}
			return st
		}
		return nextLineOrIter(st)
	}
	return st
}

// MarkProps configures a substring-highlighting [Mark] text node.
type MarkProps struct {
	Text          string
	Filter        string
	CaseSensitive bool
	Color         ColorRole
	Style         style.Style
	TestID        string
}

// Mark renders Text with every occurrence of Filter (ignoring case unless CaseSensitive) in
// bold, in the palette's highlight text color or the role color of Color. Like the reference
// NeoMark it paints no background of its own: matches keep the background they are drawn on.
func Mark(props MarkProps) matrix.Node {
	return matrix.FC(markComponent, props)
}

func markComponent(c *matrix.Ctx, p MarkProps) matrix.Node {
	th := UseTheme(c)
	fg := th.Palette.FG.ToStyleColor()
	if p.Style.FG.IsSet() {
		fg = p.Style.FG
	}
	if p.Filter == "" || p.Text == "" {
		return matrix.TextProps(p.Text, matrix.HostProps{TestID: p.TestID, Style: style.Style{FG: fg}})
	}

	// Reference NeoMark: <mark> in --neo-text-color-highlight, bold, background inherited.
	hiFG := th.Palette.FGHighlight.ToStyleColor()
	if p.Color != ColorDefault {
		hiFG = th.Palette.RoleColor(p.Color).ToStyleColor()
	}
	hiBG := style.NoColor

	type runeSpan struct {
		r     rune
		start int
		end   int
	}
	textRunes := make([]runeSpan, 0, len(p.Text))
	for i, r := range p.Text {
		if n := len(textRunes); n > 0 {
			textRunes[n-1].end = i
		}
		textRunes = append(textRunes, runeSpan{r: r, start: i})
	}
	if n := len(textRunes); n > 0 {
		textRunes[n-1].end = len(p.Text)
	}
	filterRunes := []rune(p.Filter)
	if len(filterRunes) == 0 {
		return matrix.TextProps(p.Text, matrix.HostProps{TestID: p.TestID, Style: style.Style{FG: fg}})
	}

	var spans []matrix.Node
	unlitIdx := 0
	for i := 0; i < len(textRunes); {
		matched := false
		if i+len(filterRunes) <= len(textRunes) {
			matched = true
			for j, fr := range filterRunes {
				tr := textRunes[i+j].r
				if p.CaseSensitive {
					if tr != fr {
						matched = false
						break
					}
				} else if !runeEqualFold(tr, fr) {
					matched = false
					break
				}
			}
		}
		if !matched {
			i++
			continue
		}
		if i > unlitIdx {
			spans = append(spans, matrix.Text(p.Text[textRunes[unlitIdx].start:textRunes[i].start], style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
		}
		matchEnd := textRunes[i+len(filterRunes)-1].end
		spans = append(spans, matrix.Text(p.Text[textRunes[i].start:matchEnd], style.Style{
			FG:       hiFG,
			BG:       hiBG,
			Attrs:    style.AttrBold,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}))
		i += len(filterRunes)
		unlitIdx = i
	}
	if unlitIdx < len(textRunes) {
		spans = append(spans, matrix.Text(p.Text[textRunes[unlitIdx].start:], style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
	}

	return matrix.Row(
		matrix.HostProps{TestID: p.TestID, Style: style.Style{NoShrink: true}},
		spans...,
	)
}

func runeEqualFold(a, b rune) bool {
	if a == b {
		return true
	}
	if a < 128 && b < 128 {
		if 'A' <= a && a <= 'Z' {
			a += 'a' - 'A'
		}
		if 'A' <= b && b <= 'Z' {
			b += 'a' - 'A'
		}
		return a == b
	}
	for f := unicode.SimpleFold(a); f != a; f = unicode.SimpleFold(f) {
		if f == b {
			return true
		}
	}
	return false
}

// EllipsisProps configures a line-clamped [Ellipsis] text node.
type EllipsisProps struct {
	Text     string
	MaxLines int
	Width    style.Dimension
	Style    style.Style
	TestID   string
}

// Ellipsis renders Text clamped to MaxLines (default 1) with trailing ellipsis truncation.
func Ellipsis(props EllipsisProps) matrix.Node {
	return matrix.FC(ellipsisComponent, props)
}

func ellipsisComponent(c *matrix.Ctx, p EllipsisProps) matrix.Node {
	th := UseTheme(c)
	onMeasure, box := matrix.UseMeasure(c)
	maxLines := p.MaxLines
	if maxLines <= 0 {
		maxLines = 1
	}
	st := p.Style
	if !st.FG.IsSet() {
		st.FG = th.Palette.FG.ToStyleColor()
	}
	if !p.Width.IsAuto() {
		st.Width = p.Width
	}
	if maxLines == 1 {
		st.TextWrap = style.WrapTruncate
		st.MaxHeight = 1
		return matrix.TextProps(p.Text, matrix.HostProps{TestID: p.TestID, Style: st})
	}

	st.TextWrap = style.WrapWord
	st.MaxHeight = maxLines
	st.Overflow = style.OverflowHidden
	// Reference -webkit-line-clamp: wrap at the laid-out width and end the last visible line
	// with an ellipsis whenever text is cut, whether by explicit or soft line breaks.
	text := p.Text
	width := box.W
	if w, ok := resolvedCells(p.Width); ok {
		width = w
	}
	var lines []string
	if width > 0 {
		for _, para := range strings.Split(p.Text, "\n") {
			lines = append(lines, term.WrapText(para, width, style.WrapWord)...)
		}
	} else {
		lines = strings.Split(p.Text, "\n")
	}
	if len(lines) > maxLines {
		trimmed := append([]string(nil), lines[:maxLines]...)
		last := trimmed[maxLines-1]
		lw := term.StringWidth(last)
		if width > 0 {
			lw = min(width, lw+1)
		}
		trimmed[maxLines-1] = term.Truncate(last+" …", max(2, lw), "…")
		text = strings.Join(trimmed, "\n")
	}
	st.Width = style.Pct(100)
	if !p.Width.IsAuto() {
		st.Width = p.Width
	}
	return matrix.Box(
		matrix.HostProps{OnLayout: onMeasure, Style: style.Style{Width: st.Width, NoShrink: true}},
		matrix.TextProps(text, matrix.HostProps{TestID: p.TestID, Style: st}),
	)
}
