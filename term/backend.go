package term

import (
	"encoding/base64"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/nickheyer/matrix/style"
)

// Capabilities describes modern terminal features, geometry, appearance, and host
// environment flags detected from environment variables and active terminal probing.
type Capabilities struct {
	ColorProfile      style.ColorProfile
	SyncOutput        bool // DEC Mode 2026 synchronized rendering
	KittyKeyboard     bool // Kitty keyboard enhancement protocol (CSI > 1 u)
	KittyGraphics     bool // Kitty graphics protocol (APC G)
	Sixel             bool // DEC Sixel graphics (DA1 attribute 4)
	MouseSGR          bool // SGR 1006 extended mouse coordinates
	OSC52             bool // Clipboard copy via OSC 52
	OSC8              bool // Clickable hyperlinks via OSC 8
	ColorSchemeNotify bool // DEC Mode 2031 live dark/light color-scheme notifications

	// Terminal background appearance detected via OSC 11, Mode 2031, or COLORFGBG.
	BackgroundColor  style.Color
	HasBackground    bool
	BackgroundIsDark bool // Valid when HasBackground is true

	// Terminal cell pixel geometry reported by TIOCGWINSZ or XTWINOPS CSI 16 t (0 if unknown).
	CellWidthPx  int
	CellHeightPx int

	// Terminal emulator identity reported by XTVERSION (e.g. "ghostty 1.1.0", "kitty(0.35.2)").
	TerminalName string

	// Probed reports whether active startup capability probing received at least one response.
	Probed bool

	InVSCode bool // Running inside VS Code / Cursor / VSCodium integrated terminal
	InTmux   bool // Running inside a tmux session
	InScreen bool // Running inside a GNU screen session
	InSSH    bool // Running inside an SSH session
}

// Terminal abstracts raw terminal I/O so both real TTYs and headless test drivers
// plug seamlessly into the runtime.
type Terminal interface {
	io.Reader
	io.Writer
	EnterRaw() error
	Restore() error
	Size() (width, height int, err error)
	ResizeCh() <-chan ResizeEvent
	ColorProfile() style.ColorProfile
	SetTitle(title string) error
	CopyClipboard(text string) error
	Close() error
}

// DetectColorProfile inspects environment variables to pick the highest supported fidelity.
func DetectColorProfile() style.ColorProfile {
	if os.Getenv("NO_COLOR") != "" {
		return style.ProfileNone
	}
	ct := strings.ToLower(os.Getenv("COLORTERM"))
	if strings.Contains(ct, "truecolor") || strings.Contains(ct, "24bit") {
		return style.ProfileTrueColor
	}
	t := strings.ToLower(os.Getenv("TERM"))
	switch {
	case strings.Contains(t, "direct"), strings.Contains(t, "kitty"), strings.Contains(t, "wezterm"), strings.Contains(t, "ghostty"), strings.Contains(t, "alacritty"):
		return style.ProfileTrueColor
	case strings.Contains(t, "256color"):
		return style.ProfileANSI256
	case t == "dumb", t == "":
		return style.ProfileANSI16
	default:
		return style.ProfileTrueColor
	}
}

// DetectCapabilities probes environment variables to safely enable modern terminal protocols
// without emitting unsupported escape sequences on legacy terminals (e.g. Apple_Terminal, dumb, linux console).
func DetectCapabilities() Capabilities {
	t := strings.ToLower(os.Getenv("TERM"))
	tp := strings.ToLower(os.Getenv("TERM_PROGRAM"))
	inTmux := os.Getenv("TMUX") != ""
	inScreen := os.Getenv("STY") != ""
	inSSH := os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != ""
	inVSCode := tp == "vscode" || os.Getenv("VSCODE_INJECTION") != "" || os.Getenv("VSCODE_IPC_HOOK_CLI") != "" || os.Getenv("VSCODE_GIT_IPC_HANDLE") != ""
	isKitty := os.Getenv("KITTY_WINDOW_ID") != "" || strings.Contains(t, "kitty")
	isGhostty := os.Getenv("GHOSTTY_RESOURCES_DIR") != "" || strings.Contains(t, "ghostty") || tp == "ghostty"
	isWezTerm := os.Getenv("WEZTERM_EXECUTABLE") != "" || tp == "wezterm"
	isAlacritty := strings.Contains(t, "alacritty") || tp == "alacritty"
	isFoot := strings.Contains(t, "foot")
	isITerm := tp == "iterm.app"
	isWT := os.Getenv("WT_SESSION") != ""
	isLegacy := t == "dumb" || t == "linux" || tp == "apple_terminal"

	caps := Capabilities{
		ColorProfile: DetectColorProfile(),
		SyncOutput:   !isLegacy,
		MouseSGR:     t != "dumb",
		OSC52:        !isLegacy,
		OSC8:         !isLegacy,
		// Only push Kitty keyboard protocol on terminals known to support CSI > 1 u cleanly.
		KittyKeyboard: !inTmux && !inVSCode && (isKitty || isGhostty || isWezTerm || isAlacritty || isFoot || isITerm || isWT),
		// Conservative env hints for graphics protocols; active probing confirms or refutes these at startup.
		KittyGraphics: !inTmux && !inScreen && !inVSCode && (isKitty || isGhostty || isWezTerm),
		Sixel:         !inTmux && !inScreen && isFoot,
		InVSCode:      inVSCode,
		InTmux:        inTmux,
		InScreen:      inScreen,
		InSSH:         inSSH,
	}
	if dark, ok := detectColorFGBGDark(os.Getenv("COLORFGBG")); ok {
		caps.HasBackground = true
		caps.BackgroundIsDark = dark
	}
	return caps
}

// detectColorFGBGDark interprets the legacy COLORFGBG environment variable (e.g. "15;0" dark,
// "0;15" light) as a fallback dark/light hint when active OSC 11 probing is unavailable.
func detectColorFGBGDark(val string) (dark bool, ok bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return false, false
	}
	parts := strings.Split(val, ";")
	if len(parts) < 2 {
		return false, false
	}
	bg, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil || bg < 0 || bg > 15 {
		return false, false
	}
	// Standard ANSI palette convention: 0..6 and 8 are dark; 7 and 9..15 are light.
	return bg <= 6 || bg == 8, true
}

// EnableModernModes escape sequence constants.
const (
	SeqEnterAltScreen      = "\x1b[?1049h"
	SeqExitAltScreen       = "\x1b[?1049l"
	SeqEnableMouse         = "\x1b[?1000h\x1b[?1002h\x1b[?1003h\x1b[?1006h"
	SeqDisableMouse        = "\x1b[?1006l\x1b[?1003l\x1b[?1002l\x1b[?1000l"
	SeqEnableBracketPaste  = "\x1b[?2004h"
	SeqDisableBracketPaste = "\x1b[?2004l"
	SeqEnableFocus              = "\x1b[?1004h"
	SeqDisableFocus             = "\x1b[?1004l"
	SeqPushKittyKeyboard        = "\x1b[>1u"
	SeqPopKittyKeyboard         = "\x1b[<u"
	SeqEnableColorSchemeNotify  = "\x1b[?2031h"
	SeqDisableColorSchemeNotify = "\x1b[?2031l"
	SeqHideCursor               = "\x1b[?25l"
	SeqShowCursor          = "\x1b[?25h"
	SeqResetSGR            = "\x1b[0m"
)

// FormatOSC52Clipboard returns an OSC 52 escape sequence that copies text to the host clipboard.
func FormatOSC52Clipboard(text string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
}

// FormatWindowTitle returns an OSC 2 escape sequence to set the terminal title.
func FormatWindowTitle(title string) string {
	safe := strings.NewReplacer("\x1b", "", "\x07", "", "\n", " ", "\r", "").Replace(title)
	return "\x1b]2;" + safe + "\x07"
}
