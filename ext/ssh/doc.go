// Package ssh serves Matrix terminal applications over SSH using
// golang.org/x/crypto/ssh.
//
// Each accepted SSH session runs an isolated Matrix [matrix.Engine] backed by
// an [SSHTerminal] that translates SSH channel I/O, PTY allocation (`pty-req`),
// environment forwarding (`env`), and terminal resize events (`window-change`)
// into Matrix terminal primitives and active capability probing.
//
// Use [NewServer] with [StaticHandler] or a dynamic [Handler] and [Middleware]
// chain to serve multi-tenant TUI applications with [SessionContext] and
// [UseSession], Ed25519 host-key helpers ([GenerateEd25519Signer],
// [LoadOrGenerateHostKey]), and OpenSSH authorized-keys authentication
// ([AuthorizedKeysCallback]).
package ssh
