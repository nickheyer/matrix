module github.com/nickheyer/matrix/ext/ssh

go 1.26.0

require (
	github.com/nickheyer/matrix v1.0.0
	golang.org/x/crypto v0.58.0
)

require (
	github.com/rivo/uniseg v0.4.7 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace github.com/nickheyer/matrix => ../..
