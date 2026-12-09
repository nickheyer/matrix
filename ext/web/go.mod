module github.com/nickheyer/matrix/ext/web

go 1.26.0

require (
	github.com/coder/websocket v1.8.15
	github.com/nickheyer/matrix v1.0.0
)

require (
	github.com/rivo/uniseg v0.4.7 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace github.com/nickheyer/matrix => ../..
