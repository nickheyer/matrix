package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// IconName identifies a built-in Neo Unicode icon glyph.
type IconName string

// Built-in Neo icon identifiers matching the Neo Svelte icon suite.
const (
	IconSun                IconName = "sun"
	IconMoon               IconName = "moon"
	IconTheme              IconName = "theme"
	IconClose              IconName = "close"
	IconClear              IconName = "clear"
	IconConfirm            IconName = "confirm"
	IconCancel             IconName = "cancel"
	IconAdd                IconName = "add"
	IconMinus              IconName = "minus"
	IconArrowLeft          IconName = "arrow-left"
	IconArrowRight         IconName = "arrow-right"
	IconArrowUp            IconName = "arrow-up"
	IconArrowDown          IconName = "arrow-down"
	IconDoubleChevronLeft  IconName = "double-chevron-left"
	IconDoubleChevronRight IconName = "double-chevron-right"
	IconChevronDown        IconName = "chevron-down"
	IconChevronRight       IconName = "chevron-right"
	IconSearch             IconName = "search"
	IconWatch              IconName = "watch"
	IconWatchOff           IconName = "watch-off"
	IconRefresh            IconName = "refresh"
	IconRestore            IconName = "restore"
	IconCog                IconName = "cog"
	IconPaint              IconName = "paint"
	IconPencil             IconName = "pencil"
	IconInfo               IconName = "info"
	IconSuccess            IconName = "success"
	IconWarning            IconName = "warning"
	IconError              IconName = "error"
	IconCheckboxChecked    IconName = "checkbox-checked"
	IconCheckboxEmpty      IconName = "checkbox-empty"
	IconCheckboxMixed      IconName = "checkbox-mixed"
	IconRadioChecked       IconName = "radio-checked"
	IconRadioEmpty         IconName = "radio-empty"
	IconSwitchOn           IconName = "switch-on"
	IconSwitchOff          IconName = "switch-off"
	IconCube               IconName = "cube"
	IconWave               IconName = "wave"
)

// SpinnerFrames are the Braille spinner runes used for loading states.
var SpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// SpinnerGlyph returns the Braille spinner frame for the given tick index.
func SpinnerGlyph(tick int) string {
	if len(SpinnerFrames) == 0 {
		return "*"
	}
	idx := tick % len(SpinnerFrames)
	if idx < 0 {
		idx += len(SpinnerFrames)
	}
	return SpinnerFrames[idx]
}

// IconGlyph returns a crisp single-column Unicode glyph universally supported
// across modern monospace terminal fonts.
func IconGlyph(name IconName) string {
	switch name {
	case IconSun:
		return "◎"
	case IconMoon:
		return "◕"
	case IconTheme:
		return "◔"
	case IconClose:
		return "×"
	case IconClear:
		return "✕"
	case IconConfirm:
		return "✓"
	case IconCancel:
		return "⊘" // NeoIconCancel: circle with a slash
	case IconAdd:
		return "+"
	case IconMinus:
		return "−"
	case IconArrowLeft:
		return "←"
	case IconArrowRight:
		return "→"
	case IconArrowUp:
		return "↑"
	case IconArrowDown:
		return "↓"
	case IconDoubleChevronLeft:
		return "«"
	case IconDoubleChevronRight:
		return "»"
	case IconChevronDown:
		return "▾"
	case IconChevronRight:
		return "▸"
	case IconSearch:
		return "○"
	case IconWatch:
		return "◉"
	case IconWatchOff:
		return "◎"
	case IconRefresh:
		return "↪"
	case IconRestore:
		return "↩"
	case IconCog:
		return "◈"
	case IconPaint:
		return "◈"
	case IconPencil:
		return "▸"
	case IconInfo:
		return "◦"
	case IconSuccess:
		return "✓"
	case IconWarning:
		return "▲"
	case IconError:
		return "✕"
	case IconCheckboxChecked:
		return "✓"
	case IconCheckboxEmpty:
		return " "
	case IconCheckboxMixed:
		return "−"
	case IconRadioChecked:
		return "◉"
	case IconRadioEmpty:
		return "○"
	case IconSwitchOn:
		return "●"
	case IconSwitchOff:
		return "○"
	case IconCube:
		return "◆"
	case IconWave:
		return "≈"
	default:
		return "•"
	}
}

// SourceGlyph returns the directional arrow glyph representing a [LightSource] corner.
func SourceGlyph(src LightSource) string {
	switch src {
	case SourceTopRight:
		return "↗"
	case SourceBottomRight:
		return "↘"
	case SourceBottomLeft:
		return "↙"
	default:
		return "↖"
	}
}

// Icon renders a styled Neo icon text node.
func Icon(name IconName, fg ...style.Color) matrix.Node {
	var st style.Style
	st.TextWrap = style.WrapNone
	st.NoShrink = true
	if len(fg) > 0 && fg[0].IsSet() {
		st.FG = fg[0]
	}
	return matrix.Text(IconGlyph(name), st)
}
