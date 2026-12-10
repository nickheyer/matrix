package term

import (
	"encoding/base64"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/nickheyer/matrix/graphics"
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
	MouseShapes       bool // Mouse pointer shapes via OSC 22 (kitty, Ghostty, foot, xterm)
	OSC52             bool // Clipboard copy via OSC 52
	OSC8              bool // Clickable hyperlinks via OSC 8
	ColorSchemeNotify bool // DEC Mode 2031 live dark/light color-scheme notifications

	// GraphicsPinned reports that KittyGraphics and Sixel were set by the MATRIX_GRAPHICS
	// environment variable ("off", "kitty" or "sixel") rather than detected. Probing leaves
	// pinned protocols as they are: the switch for a terminal that reports a protocol whose
	// images are not shown (a session recorded through VHS answers DA1 with Sixel), or that
	// does not answer for a protocol it has.
	GraphicsPinned bool

	// SyncHold marks a terminal that repaints the moment a synchronized update BEGINS, drawing
	// its live image placements over the text of the previous frame (Konsole). A frame bracketed
	// the usual way is then shown half-applied whenever it spans more than one PTY read, so the
	// renderer keeps the synchronized update open between frames instead: see
	// [DiffRenderer.SyncHold].
	SyncHold bool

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

// GraphicsCaps returns the graphics-subsystem projection of Capabilities.
func (c Capabilities) GraphicsCaps() graphics.Caps {
	return graphics.Caps{
		Kitty:        c.KittyGraphics,
		Sixel:        c.Sixel,
		Sextant:      c.ColorProfile == style.ProfileTrueColor,
		TrueColor:    c.ColorProfile == style.ProfileTrueColor,
		CellWidthPx:  c.CellWidthPx,
		CellHeightPx: c.CellHeightPx,
	}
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

// CapabilityProvider is an optional interface implemented by Terminal backends
// that supply pre-detected or negotiated terminal capabilities.
type CapabilityProvider interface {
	Capabilities() Capabilities
}

// CapabilityApplier is an optional interface implemented by Terminal backends
// that synchronize runtime mode flags when startup capability probing completes.
type CapabilityApplier interface {
	ApplyCapabilities(Capabilities)
}

// AltScreenController is an optional interface implemented by Terminal backends
// supporting inline rendering by toggling alternate screen buffer entry.
type AltScreenController interface {
	SetAltScreen(enabled bool)
}

// OutputGate is an optional interface implemented by Terminal backends whose process can be
// suspended and continued by job control (SIGTSTP / SIGCONT). While the process is suspended
// the screen belongs to the shell, and when it continues, frames the renderer produced before
// it learned of the resume ([ResizeEvent] with Resumed set) are relative to a screen that no
// longer exists: written out, they would overwrite the shell's lines.
//
// A consumer that calls GateOutputOnSuspend promises to call ResumeOutput once it has seen the
// Resumed event and reset its renderer. In between - from the suspend on - the terminal
// discards what is written to it.
type OutputGate interface {
	GateOutputOnSuspend()
	ResumeOutput()
}

// ClipboardReader is an optional interface implemented by Terminal backends
// that support reading clipboard contents.
type ClipboardReader interface {
	ReadClipboard() (string, error)
}

// DetectColorProfile inspects environment variables to pick the highest supported fidelity.
func DetectColorProfile() style.ColorProfile {
	return DetectColorProfileFromEnv(os.Getenv)
}

// DetectColorProfileFromEnv inspects environment variables supplied by getenv to
// determine the highest color fidelity the terminal is known to support.
//
// 24-bit colour is only claimed on evidence: COLORTERM says so, or the terminal identifies
// itself as one that draws it. A terminal that does not understand the 24-bit SGR form reads its
// colour components as separate attributes (blink, reverse, ...), so guessing wrong is worse
// than a slightly coarser palette. Everything else gets 256 colours, except the few terminal
// types that are known to stop at 16. The engine's startup probe raises the profile again when
// the terminal that actually answers turns out to support more (see [ProbeState]).
func DetectColorProfileFromEnv(getenv func(string) string) style.ColorProfile {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if getenv("NO_COLOR") != "" {
		return style.ProfileNone
	}
	ct := strings.ToLower(getenv("COLORTERM"))
	if strings.Contains(ct, "truecolor") || strings.Contains(ct, "24bit") {
		return style.ProfileTrueColor
	}
	t := strings.ToLower(getenv("TERM"))
	for _, name := range [...]string{"direct", "kitty", "wezterm", "ghostty", "alacritty", "foot", "contour", "iterm"} {
		if strings.Contains(t, name) {
			return style.ProfileTrueColor
		}
	}
	// Variables a terminal exports about itself. Inside GNU screen they describe the terminal
	// screen was started from, while it is screen that interprets the output (and, before
	// version 5, does not understand 24-bit colour).
	if getenv("STY") == "" {
		for _, key := range [...]string{"KITTY_WINDOW_ID", "GHOSTTY_RESOURCES_DIR", "WEZTERM_EXECUTABLE", "WT_SESSION", "KONSOLE_VERSION", "VTE_VERSION"} {
			if getenv(key) != "" {
				return style.ProfileTrueColor
			}
		}
		switch strings.ToLower(getenv("TERM_PROGRAM")) {
		case "iterm.app", "wezterm", "ghostty", "vscode", "hyper", "mintty", "rio", "warpterminal", "tabby", "zed":
			return style.ProfileTrueColor
		}
	}
	switch {
	case strings.Contains(t, "256color"):
		return style.ProfileANSI256
	case t == "", t == "dumb", t == "linux", t == "ansi", t == "cygwin", t == "screen", t == "tmux", t == "eterm",
		strings.HasPrefix(t, "vt"), strings.HasPrefix(t, "rxvt"), strings.HasPrefix(t, "screen."), strings.HasSuffix(t, "-16color"):
		return style.ProfileANSI16
	default:
		return style.ProfileANSI256
	}
}

// DetectCapabilities probes environment variables to safely enable modern terminal protocols
// without emitting unsupported escape sequences on legacy terminals (e.g. Apple_Terminal, dumb, linux console).
func DetectCapabilities() Capabilities {
	return DetectCapabilitiesFromEnv(os.Getenv)
}

// DetectCapabilitiesFromEnv detects terminal capabilities from environment variables
// supplied by getenv (e.g., per-session SSH environment maps). MATRIX_GRAPHICS=off, kitty or
// sixel pins the native graphics protocols (see [Capabilities.GraphicsPinned]).
func DetectCapabilitiesFromEnv(getenv func(string) string) Capabilities {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	t := strings.ToLower(getenv("TERM"))
	tp := strings.ToLower(getenv("TERM_PROGRAM"))
	inTmux := getenv("TMUX") != ""
	inScreen := getenv("STY") != ""
	inSSH := getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != ""
	inVSCode := tp == "vscode" || getenv("VSCODE_INJECTION") != "" || getenv("VSCODE_IPC_HOOK_CLI") != "" || getenv("VSCODE_GIT_IPC_HANDLE") != ""
	isKitty := getenv("KITTY_WINDOW_ID") != "" || strings.Contains(t, "kitty")
	isGhostty := getenv("GHOSTTY_RESOURCES_DIR") != "" || strings.Contains(t, "ghostty") || tp == "ghostty"
	isWezTerm := getenv("WEZTERM_EXECUTABLE") != "" || tp == "wezterm"
	isAlacritty := strings.Contains(t, "alacritty") || tp == "alacritty"
	isFoot := strings.Contains(t, "foot")
	isITerm := tp == "iterm.app"
	isWT := getenv("WT_SESSION") != ""
	isLegacy := t == "dumb" || t == "linux" || tp == "apple_terminal"
	isKonsole := getenv("KONSOLE_VERSION") != "" && tp == "" && !inTmux && !inScreen && !inVSCode &&
		!isKitty && !isGhostty && !isWezTerm && !isAlacritty && !isFoot && !isWT

	caps := Capabilities{
		ColorProfile: DetectColorProfileFromEnv(getenv),
		SyncOutput:   !isLegacy,
		SyncHold:     isKonsole && !isLegacy,
		MouseSGR:     t != "dumb",
		// A multiplexer does not pass pointer shapes on to the terminal it is attached to.
		MouseShapes: !inTmux && !inScreen && (isKitty || isGhostty || isFoot),
		OSC52:       !isLegacy,
		OSC8:        !isLegacy,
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
	if dark, ok := detectColorFGBGDark(getenv("COLORFGBG")); ok {
		caps.HasBackground = true
		caps.BackgroundIsDark = dark
	}
	pinGraphics(&caps, getenv("MATRIX_GRAPHICS"))
	return caps
}

// pinGraphics sets the native graphics protocols to what a MATRIX_GRAPHICS value asks for.
// Any other value leaves them to detection.
func pinGraphics(caps *Capabilities, value string) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "off":
		caps.KittyGraphics, caps.Sixel = false, false
	case "kitty":
		caps.KittyGraphics, caps.Sixel = true, false
	case "sixel":
		caps.KittyGraphics, caps.Sixel = false, true
	default:
		return
	}
	caps.GraphicsPinned = true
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

// Terminal control escape sequence constants.
const (
	SeqEnterAltScreen           = "\x1b[?1049h"
	SeqExitAltScreen            = "\x1b[?1049l"
	SeqEnableMouse              = "\x1b[?1000h\x1b[?1002h\x1b[?1003h\x1b[?1006h"
	SeqDisableMouse             = "\x1b[?1006l\x1b[?1003l\x1b[?1002l\x1b[?1000l"
	SeqEnableBracketPaste       = "\x1b[?2004h"
	SeqDisableBracketPaste      = "\x1b[?2004l"
	SeqEnableFocus              = "\x1b[?1004h"
	SeqDisableFocus             = "\x1b[?1004l"
	SeqPushKittyKeyboard        = "\x1b[>1u"
	SeqPopKittyKeyboard         = "\x1b[<u"
	SeqEnableColorSchemeNotify  = "\x1b[?2031h"
	SeqDisableColorSchemeNotify = "\x1b[?2031l"
	SeqBeginSyncOutput          = "\x1b[?2026h"
	SeqEndSyncOutput            = "\x1b[?2026l"
	SeqHideCursor               = "\x1b[?25l"
	SeqShowCursor               = "\x1b[?25h"
	SeqResetSGR                 = "\x1b[0m"
	// SeqSaveCursor (DECSC) and SeqRestoreCursor (DECRC) save and restore the cursor position.
	// An inline frame saves the last row of its block, and a terminal backend restores it
	// before handing the screen to the shell on suspend.
	SeqSaveCursor    = "\x1b7"
	SeqRestoreCursor = "\x1b8"
)

// x11PointerNames are the names of the X11 cursor font that xterm expects in OSC 22, for each
// CSS cursor keyword the other terminals take.
var x11PointerNames = map[style.MouseShape]string{
	style.MouseShapeDefault:    "left_ptr",
	style.MouseShapePointer:    "hand2",
	style.MouseShapeText:       "xterm",
	style.MouseShapeCrosshair:  "crosshair",
	style.MouseShapeMove:       "fleur",
	style.MouseShapeGrab:       "hand1",
	style.MouseShapeGrabbing:   "hand1",
	style.MouseShapeResizeEW:   "sb_h_double_arrow",
	style.MouseShapeResizeNS:   "sb_v_double_arrow",
	style.MouseShapeNotAllowed: "X_cursor",
	style.MouseShapeWait:       "watch",
	style.MouseShapeProgress:   "watch",
	style.MouseShapeHelp:       "question_arrow",
}

// FormatMouseShape returns the OSC 22 sequence that changes the mouse pointer to shape, or back
// to the terminal's own pointer for [style.MouseShapeAuto]. Most terminals that implement
// pointer shapes take CSS cursor keywords and reset on an empty name; xterm takes the names of
// the X11 cursor font and ignores an empty one, so its stock pointer ("xterm", the I-beam) is
// named explicitly. x11Names selects the xterm dialect (see [Capabilities.MouseShapeX11Names]).
func FormatMouseShape(shape style.MouseShape, x11Names bool) string {
	name := ""
	switch {
	case x11Names:
		// xterm ignores an empty name - and so would keep whatever shape was set last - so a
		// shape without an X11 name falls back to the stock pointer like MouseShapeAuto does.
		name = x11PointerNames[shape]
		if name == "" {
			name = "xterm"
		}
	case shape != style.MouseShapeAuto:
		// A value that is not one of the shapes has no keyword (String reports it as "auto"):
		// it resets the pointer, like MouseShapeAuto.
		if name = shape.String(); name == style.MouseShapeAuto.String() {
			name = ""
		}
	}
	return "\x1b]22;" + name + "\x1b\\"
}

// MouseShapeX11Names reports whether the terminal names pointer shapes after the X11 cursor
// font rather than after the CSS cursor keywords: xterm does.
func (c Capabilities) MouseShapeX11Names() bool {
	return xtermVersion(strings.ToLower(c.TerminalName)) > 0
}

// sendLatestResize queues ev on ch without blocking. When ch is full the oldest queued events
// are dropped to make room: a consumer that falls behind must still end up with the final size.
func sendLatestResize(ch chan ResizeEvent, ev ResizeEvent) {
	for {
		select {
		case ch <- ev:
			return
		default:
		}
		select {
		case dropped := <-ch:
			// The fact that the program was resumed must survive being superseded.
			ev.Resumed = ev.Resumed || dropped.Resumed
		default:
		}
	}
}

// FormatOSC52Clipboard returns an OSC 52 escape sequence that copies text to the host clipboard.
func FormatOSC52Clipboard(text string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
}

// FormatWindowTitle returns an OSC 2 escape sequence to set the terminal title. Control
// characters are removed (newlines and tabs become spaces): any C0/C1 control inside the
// sequence (ESC, BEL, CAN, SUB, ST, ...) would end or abort it and let the rest of the title be
// executed or printed on screen.
func FormatWindowTitle(title string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
			return -1
		}
		return r
	}, title)
	return "\x1b]2;" + safe + "\x07"
}
