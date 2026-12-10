package neo

import (
	"fmt"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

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
	Linger        time.Duration // pause after the final line in KeepLines mode before OnComplete
	Iterations    int           // times the lines play before OnComplete (0 = once)
	Infinite      bool          // play forever, ignoring Iterations
	KeepLines     bool          // keep completed lines stacked vertically instead of replacing each line
	LinePrefix    string        // optional prefix printed before each row in KeepLines mode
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
	twPauseNext
	twPauseDone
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
	lingerDur := max(0, p.Linger)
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
	if p.KeepLines && p.Mode == TypewriterWrite && st.phase == twDone && st.lineIdx+1 < len(p.Lines) {
		st = twState{phase: twWrite, lineIdx: st.lineIdx + 1, charIdx: 0, iter: st.iter}
		setSt(st)
	}

	tickDur := speed
	switch st.phase {
	case twDelete:
		tickDur = delSpeed
	case twDone:
		tickDur = 0
	}

	matrix.UseInterval(c, tickDur, func() {
		setSt(advanceTypewriter(st, p.Lines, p.Mode, maxIters, p.Infinite, p.KeepLines, pauseDur, lingerDur, speed, p.OnType, p.OnComplete))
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
	if showCaret && !(p.KeepLines && st.phase == twDone) {
		lit := true
		if st.phase == twPause || st.phase == twPauseNext || st.phase == twPauseDone {
			totalPause := pauseDur
			if st.phase == twPauseDone && lingerDur > 0 {
				totalPause = lingerDur
			}
			elapsed := time.Duration(max(0, int(totalPause/speed)-st.pauseTicks)) * speed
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

	if !p.KeepLines {
		return matrix.TextProps(shown, matrix.HostProps{
			TestID: p.TestID,
			Style:  textSt,
		})
	}

	rows := make([]matrix.Node, 0, len(p.Lines))
	for i, line := range p.Lines {
		var body matrix.Node
		switch {
		case st.phase == twDone || i < st.lineIdx:
			body = matrix.Text(line, textSt)
		case i == st.lineIdx:
			body = matrix.Text(shown, textSt)
		default:
			body = matrix.Text(" ", textSt)
		}
		if p.LinePrefix != "" {
			rows = append(rows, matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1)}},
				Text(TextProps{Content: p.LinePrefix, Secondary: true}),
				body,
			).WithKey(fmt.Sprintf("tw-line-%d", i)))
		} else {
			rows = append(rows, matrix.Keyed(fmt.Sprintf("tw-line-%d", i), body))
		}
	}
	return matrix.Col(matrix.HostProps{TestID: p.TestID, Style: style.Style{FlexGrow: 1}}, rows...)
}

func advanceTypewriter(
	st twState,
	lines []string,
	mode TypewriterMode,
	maxIters int,
	infinite, keepLines bool,
	pauseDur, lingerDur, speed time.Duration,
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
		if keepLines && mode == TypewriterWrite {
			if st.lineIdx+1 < len(lines) && pauseDur > 0 {
				st.phase = twPauseNext
				st.pauseTicks = max(1, int(pauseDur/speed))
				return st
			}
			if st.lineIdx+1 >= len(lines) && !infinite && st.iter+1 >= maxIters && lingerDur > 0 {
				st.phase = twPauseDone
				st.pauseTicks = max(1, int(lingerDur/speed))
				return st
			}
		}
		return nextLineOrIter(st)

	case twPause:
		st.pauseTicks--
		if st.pauseTicks <= 0 {
			st.phase = twDelete
		}
		return st

	case twPauseNext, twPauseDone:
		st.pauseTicks--
		if st.pauseTicks <= 0 {
			return nextLineOrIter(st)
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
