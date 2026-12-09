package ssh

import (
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// TERM arrives with pty-req and env requests and is kept for the whole session as Session.Term.
// A terminal type name is short: one longer than maxTermNameLen is refused, as an env request
// over the environment budget is, and the refused request changes nothing.
func TestTermNameLengthIsBounded(t *testing.T) {
	st := NewSSHTerminal(newMockSSHChannel())

	huge := strings.Repeat("x", 100<<10)
	if st.handlePTYReqPayload(ssh.Marshal(&ptyRequestMsg{Term: huge, Columns: 100, Rows: 30})) {
		t.Errorf("pty-req with a %d-byte TERM was accepted", len(huge))
	}
	if got := st.Term(); got != "" {
		t.Errorf("Term() = %d bytes after a refused pty-req, want empty", len(got))
	}
	if v, ok := st.Env()["TERM"]; ok {
		t.Errorf("env TERM = %d bytes after a refused pty-req, want unset", len(v))
	}
	if w, h, _ := st.Size(); w != defaultTermWidth || h != defaultTermHeight {
		t.Errorf("refused pty-req resized the terminal to %dx%d", w, h)
	}
	// The refused TERM is not charged to the environment budget.
	if !st.handleEnvPayload(ssh.Marshal(&envRequestMsg{Name: "LANG", Value: strings.Repeat("u", maxEnvBytes-len("LANG"))})) {
		t.Error("env request within the budget refused after a refused pty-req")
	}

	// TERM forwarded with an env request is held to the same bound.
	st2 := NewSSHTerminal(newMockSSHChannel())
	long := strings.Repeat("x", maxTermNameLen+1)
	if st2.handleEnvPayload(ssh.Marshal(&envRequestMsg{Name: "TERM", Value: long})) {
		t.Errorf("env TERM of %d bytes was accepted", len(long))
	}
	if got := st2.Term(); got != "" {
		t.Errorf("Term() = %d bytes after a refused env TERM, want empty", len(got))
	}

	// Real names, and names up to the bound, still work through both requests.
	edge := strings.Repeat("t", maxTermNameLen)
	if !st2.handleEnvPayload(ssh.Marshal(&envRequestMsg{Name: "TERM", Value: "screen-256color"})) || st2.Term() != "screen-256color" {
		t.Errorf("env TERM screen-256color: Term() = %q", st2.Term())
	}
	if !st2.handlePTYReqPayload(ssh.Marshal(&ptyRequestMsg{Term: edge, Columns: 100, Rows: 30})) || st2.Term() != edge {
		t.Errorf("pty-req with a %d-byte TERM refused", len(edge))
	}
	if !st2.handlePTYReqPayload(ssh.Marshal(&ptyRequestMsg{Term: "xterm-256color", Columns: 100, Rows: 30})) || st2.Term() != "xterm-256color" {
		t.Errorf("pty-req xterm-256color: Term() = %q", st2.Term())
	}
	if w, h, _ := st2.Size(); w != 100 || h != 30 {
		t.Errorf("Size() = %dx%d after pty-req 100x30", w, h)
	}
}

// Columns and rows are clamped each on their own, and a window-change that carries only one of
// them keeps the other, so the terminal never exceeds maxTermCols x maxTermRows cells.
func TestWindowChangeClampsEachDimension(t *testing.T) {
	st := NewSSHTerminal(newMockSSHChannel())
	steps := []struct {
		cols, rows   uint32
		wantW, wantH int
	}{
		{0xffffffff, 0, maxTermCols, defaultTermHeight},
		{0, 0xffffffff, maxTermCols, maxTermRows},
		{90, 0, 90, maxTermRows},
		{0, 30, 90, 30},
		{0xffffffff, 0xffffffff, maxTermCols, maxTermRows},
	}
	for _, s := range steps {
		if !st.handleWindowChangePayload(ssh.Marshal(&windowChangeMsg{Columns: s.cols, Rows: s.rows})) {
			t.Fatalf("window-change %dx%d refused", s.cols, s.rows)
		}
		if w, h, _ := st.Size(); w != s.wantW || h != s.wantH {
			t.Fatalf("window-change %dx%d: Size() = %dx%d, want %dx%d", s.cols, s.rows, w, h, s.wantW, s.wantH)
		}
	}
	st.Resize(1<<30, -1, 0, 0)
	if w, h, _ := st.Size(); w != maxTermCols || h != maxTermRows {
		t.Fatalf("Resize(1<<30, -1): Size() = %dx%d", w, h)
	}
}
