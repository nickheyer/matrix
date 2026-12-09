# Matrix 1M-Row VDOM Engine — VHS Demo Tape
# Render with: vhs docs/demos/dom.tape

Output docs/demos/dom.webm

Set Shell "bash"
Set FontSize 14
Set Width 1400
Set Height 820
Set Theme "TokyoNight"
Set Padding 12
Set TypingSpeed 45ms
Set Framerate 30

Hide
Type `export PS1='$ ' && rm -rf /tmp/matrix-dom-bin && mkdir -p /tmp/matrix-dom-bin && export PATH="/tmp/matrix-dom-bin:$PATH" && go build -o /tmp/matrix-dom-bin/dom ./examples/dom && echo __READY""_DONE__`
Enter
Wait+Screen@60s /__READY_DONE__/
Type "clear"
Enter
Sleep 250ms
Show

Type "dom"
Enter
Wait+Screen /1,000,000/
Sleep 1.4s

# Scroll smoothly through live 1,000,000-row virtualized grid & jump to row 1M
Down 5
Sleep 250ms
PageDown 3
Sleep 400ms
Type "G"
Sleep 1.2s
Type "g"
Sleep 600ms

# Filter 1,000,000 live rows off the UI thread with zero blocking
Type "/"
Sleep 250ms
Type "critical"
Sleep 900ms
Type " eu-central"
Sleep 900ms
Enter
Sleep 500ms

# Non-blocking sort over live filtered matches (CPU desc -> LAT desc)
Type "s"
Sleep 1.1s
Type "s"
Sleep 1.0s

# Open live Fiber DevTools over the running 1M-row table
Type "d"
Sleep 2.2s
Escape
Sleep 400ms

Ctrl+Q
Sleep 350ms
