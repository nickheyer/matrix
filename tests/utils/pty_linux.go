//go:build linux

package utils

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// PTY is a pseudo-terminal for tests of the platform TTY backend. The application under test is
// given [PTY.Slave] as its terminal; the test plays the terminal emulator on the other end,
// reading what the application writes and typing its input.
type PTY struct {
	// Slave is the terminal side, for [matrix.OpenTTY] or for a child process's stdin and stdout.
	Slave *os.File

	tb     TB
	master *os.File
	mu     sync.Mutex
	out    strings.Builder
}

// OpenPTY opens a pseudo-terminal that is closed when the test ends. It reports false where the
// system has none to give, such as a sandbox without /dev/ptmx.
func OpenPTY(tb TB) (*PTY, bool) {
	tb.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, false
	}
	slave, err := openPTYSlave(master)
	if err != nil {
		_ = master.Close()
		return nil, false
	}
	p := &PTY{Slave: slave, tb: tb, master: master}
	go p.record()
	tb.Cleanup(func() {
		_ = slave.Close()
		_ = master.Close()
	})
	return p, true
}

func openPTYSlave(master *os.File) (*os.File, error) {
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return nil, err
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return nil, err
	}
	return os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
}

func (p *PTY) record() {
	buf := make([]byte, 4096)
	for {
		n, err := p.master.Read(buf)
		p.mu.Lock()
		p.out.Write(buf[:n])
		p.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// SetSize sets the window size the terminal reports, in cells and in pixels.
func (p *PTY) SetSize(cols, rows, widthPx, heightPx int) {
	p.tb.Helper()
	ws := &unix.Winsize{Col: uint16(cols), Row: uint16(rows), Xpixel: uint16(widthPx), Ypixel: uint16(heightPx)}
	if err := unix.IoctlSetWinsize(int(p.master.Fd()), unix.TIOCSWINSZ, ws); err != nil {
		p.tb.Fatalf("utils: setting the PTY window size: %v", err)
	}
}

// Type sends input to the application the way typing at the terminal does.
func (p *PTY) Type(input string) {
	p.tb.Helper()
	if _, err := p.master.WriteString(input); err != nil {
		p.tb.Fatalf("utils: typing into the PTY: %v", err)
	}
}

// Output returns everything written to the terminal so far.
func (p *PTY) Output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.String()
}

// WaitOutput waits until substr has been written to the terminal, failing the test after 5s.
func (p *PTY) WaitOutput(substr string) {
	p.tb.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(p.Output(), substr) {
		if time.Now().After(deadline) {
			p.tb.Fatalf("utils: the terminal was never sent %q; it was sent %q", substr, p.Output())
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// Raw reports whether the terminal is in raw mode: it neither echoes nor edits input lines, does
// not turn control characters into signals, and passes output through untouched.
func (p *PTY) Raw() bool {
	p.tb.Helper()
	tio, err := unix.IoctlGetTermios(int(p.Slave.Fd()), unix.TCGETS)
	if err != nil {
		p.tb.Fatalf("utils: reading the PTY's terminal modes: %v", err)
		return false
	}
	return tio.Lflag&(unix.ECHO|unix.ICANON|unix.ISIG) == 0 && tio.Oflag&unix.OPOST == 0
}
