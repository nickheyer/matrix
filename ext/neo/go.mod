module github.com/nickheyer/matrix/ext/neo

go 1.26.0

require (
	github.com/nickheyer/matrix v1.0.0
	github.com/rivo/uniseg v0.4.7
)

require golang.org/x/sys v0.50.0 // indirect

replace github.com/nickheyer/matrix => ../..
