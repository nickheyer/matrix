package ssh

import (
	"context"
	"net"

	"github.com/nickheyer/matrix"
	"golang.org/x/crypto/ssh"
)

// Session describes an authenticated SSH client session running a Matrix application.
type Session struct {
	// User is the authenticated SSH username reported by the connection metadata.
	User string

	// RemoteAddr is the client's network address for the SSH connection.
	RemoteAddr net.Addr

	// LocalAddr is the server's local network address that accepted the connection.
	LocalAddr net.Addr

	// PublicKey holds the verified client public key for publickey authentication,
	// or nil when another authentication method was used.
	PublicKey ssh.PublicKey

	// Permissions contains the SSH permissions returned by the server's
	// authentication callback, if any.
	Permissions *ssh.Permissions

	// Env holds a snapshot of environment variables forwarded by the client prior
	// to starting the shell or exec session.
	Env map[string]string

	// Term is the terminal type requested by the client via pty-req or the TERM
	// environment variable.
	Term string

	// Command holds the parsed command and arguments for exec requests, or nil
	// for interactive shell sessions.
	Command []string

	// Context is the session-scoped context canceled when the session ends, an
	// idle timeout elapses, or the server shuts down.
	Context context.Context

	// Terminal is the SSHTerminal adapting the underlying SSH channel and PTY
	// state into a Matrix terminal backend.
	Terminal *SSHTerminal
}

// SessionContext supplies the active [*Session] to Matrix components rendered
// inside an SSH session.
var SessionContext = matrix.NewContext[*Session]("matrix-ssh.Session", nil)

// UseSession returns the active [*Session] from [SessionContext], or nil when
// called outside an SSH session provider.
func UseSession(c *matrix.Ctx) *Session {
	if c == nil {
		return nil
	}
	return matrix.UseContext(c, SessionContext)
}
