// Package devtools provides the live DevTools Pro inspector overlay and
// out-of-process Unix-domain-socket attach server for Matrix applications.
//
// Enable the in-process F12 / Ctrl+Shift+D overlay via [Option] or [Attach], or
// bind a remote inspection socket with [WithUnixSocket] or [ServeUnix] and
// attach from a separate terminal using [ConnectUnix] and [RunRemoteTUI].
package devtools
