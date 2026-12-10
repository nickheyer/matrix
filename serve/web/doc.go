// Package web serves Matrix terminal applications over HTTP and WebSockets using
// an embedded xterm.js browser host.
//
// Out-of-band terminal lifecycle events (viewport resizing, dark/light color scheme
// synchronization, clipboard updates, window title updates, heartbeats, and session
// exit notifications) travel as JSON [ControlMessage] text frames alongside raw
// ANSI/UTF-8 binary frames.
//
// Use [NewHandler] or [NewServer] with [StaticHandler] or a custom [HandlerFunc]
// to expose any Matrix TUI component tree to browsers, and call [UseSession] inside
// components to inspect HTTP upgrade request metadata.
package web
