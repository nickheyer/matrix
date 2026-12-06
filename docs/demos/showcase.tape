# Matrix Mission Control Showcase — VHS Demo Tape
# Render with: vhs docs/demos/showcase.tape

Output docs/demos/showcase.gif

Set Shell "bash"
Set FontSize 14
Set Width 1400
Set Height 820
Set Theme "TokyoNight"
Set Padding 12
Set TypingSpeed 45ms

Hide
Type "go build -o /tmp/matrix-showcase ./cmd/showcase && clear"
Enter
Wait+Screen /$/
Show

Type "/tmp/matrix-showcase"
Enter
Sleep 1.5s

# Browse 100,000-row virtualized fleet grid
Down 6
Sleep 300ms
PageDown
Sleep 400ms
End
Sleep 600ms

# Switch through Telemetry, Explorer, and Fiber Lab tabs
Type "\x1bOQ"
Sleep 1.2s
Type "\x1bOR"
Sleep 1.2s
Type "\x1bOS"
Sleep 1.2s

# Open Command Palette and switch theme live
Ctrl+K
Sleep 500ms
Type "Matrix Neon"
Sleep 400ms
Enter
Sleep 1.0s

# Open F12 live Fiber DevTools
Type "\x1b[24~"
Sleep 1.4s
Escape
Sleep 400ms

Ctrl+Q
Sleep 400ms
