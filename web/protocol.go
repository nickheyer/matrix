package web

import "encoding/json"

// Control message type identifiers exchanged over JSON text WebSocket frames.
const (
	// MsgResize reports browser terminal dimensions and optional cell pixel sizes.
	MsgResize = "resize"
	// MsgTheme reports browser prefers-color-scheme dark/light state.
	MsgTheme = "theme"
	// MsgClipboard carries clipboard text between browser and Matrix runtime.
	MsgClipboard = "clipboard"
	// MsgTitle updates the browser document title from [WebTerminal.SetTitle] calls.
	MsgTitle = "title"
	// MsgPing requests a JSON pong heartbeat response.
	MsgPing = "ping"
	// MsgPong acknowledges a JSON ping heartbeat request.
	MsgPong = "pong"
	// MsgExit notifies the browser that the remote Matrix session has terminated.
	MsgExit = "exit"
)

// ControlMessage represents an out-of-band JSON control frame exchanged on text
// WebSocket frames alongside raw ANSI/UTF-8 binary terminal I/O frames.
type ControlMessage struct {
	// Type identifies the control message kind (one of MsgResize, MsgTheme,
	// MsgClipboard, MsgTitle, MsgPing, MsgPong, or MsgExit).
	Type string `json:"type"`
	// Cols is the terminal viewport width in character cells for MsgResize.
	Cols int `json:"cols,omitempty"`
	// Rows is the terminal viewport height in character cells for MsgResize.
	Rows int `json:"rows,omitempty"`
	// CellWidth is the CSS pixel width of a single terminal cell for MsgResize.
	CellWidth int `json:"cellWidth,omitempty"`
	// CellHeight is the CSS pixel height of a single terminal cell for MsgResize.
	CellHeight int `json:"cellHeight,omitempty"`
	// Dark reports whether the browser prefers a dark color scheme for MsgTheme.
	Dark *bool `json:"dark,omitempty"`
	// Text carries UTF-8 clipboard contents for MsgClipboard.
	Text string `json:"text,omitempty"`
	// Title carries the browser page title for MsgTitle.
	Title string `json:"title,omitempty"`
	// Code carries the numeric session exit code for MsgExit.
	Code int `json:"code,omitempty"`
	// Reason carries a human-readable termination description for MsgExit.
	Reason string `json:"reason,omitempty"`
}

func encodeControl(msg ControlMessage) ([]byte, error) {
	return json.Marshal(msg)
}

func decodeControl(data []byte) (ControlMessage, error) {
	var msg ControlMessage
	err := json.Unmarshal(data, &msg)
	return msg, err
}
