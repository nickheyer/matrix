module github.com/nickheyer/matrix/examples

go 1.26.0

require (
	github.com/nickheyer/matrix v1.0.0
	github.com/nickheyer/matrix/ssh v1.0.0
	github.com/nickheyer/matrix/syntax v1.0.0
	github.com/nickheyer/matrix/web v1.0.0
	golang.org/x/crypto v0.58.0
)

require (
	github.com/alecthomas/chroma/v2 v2.27.0 // indirect
	github.com/coder/websocket v1.8.15 // indirect
	github.com/dlclark/regexp2/v2 v2.2.1 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace (
	github.com/nickheyer/matrix => ../
	github.com/nickheyer/matrix/ssh => ../ssh
	github.com/nickheyer/matrix/syntax => ../syntax
	github.com/nickheyer/matrix/web => ../web
)
