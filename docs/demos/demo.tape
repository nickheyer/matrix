# Matrix Unified Showcase — VHS Demo Tape
# Render with: vhs docs/demos/demo.tape

Output docs/demos/demo.webm

Set Shell "bash"
Set FontSize 14
Set Width 1400
Set Height 820
Set Theme "TokyoNight"
Set Padding 12
Set TypingSpeed 45ms
Set Framerate 30

Hide
Type `export PS1='$ ' && rm -rf /tmp/matrix-demo-bin /tmp/construct && mkdir -p /tmp/matrix-demo-bin /tmp/construct/{cmd,docs} && export PATH="/tmp/matrix-demo-bin:$PATH" && go build -o /tmp/matrix-demo-bin/neodos ./examples/neodos && go build -o /tmp/matrix-demo-bin/3d-renderer ./examples/3d-renderer && go build -o /tmp/matrix-demo-bin/explorer-bin ./examples/explorer && printf '#!/usr/bin/env bash\nexec /tmp/matrix-demo-bin/explorer-bin -graphics=halfblock "$@"\n' > /tmp/matrix-demo-bin/explorer && chmod +x /tmp/matrix-demo-bin/explorer && cp docs/demos/assets/1.png /tmp/construct/capture_4b8e.png && cp docs/demos/assets/2.png /tmp/construct/snapshot_9f2c.png && printf 'package main\n\nimport "fmt"\n\nfunc main() {\n\tmsg := "construct online"\n\n\tfmt.Println(msg)\n}\n' > /tmp/construct/main.go && printf 'package cmd\n\nfunc Boot() string { return "ready" }\n' > /tmp/construct/cmd/node.go && printf '# Construct Notes\n\n- Signal link active\n- HalfBlock preview enabled\n' > /tmp/construct/docs/notes.md && echo __READY""_DONE__`
Enter
Wait+Screen@60s /__READY_DONE__/
Type "clear"
Enter
Sleep 250ms
Show

# Act 1: NEODOS (Matrix green falling text + nested DOS prompt)
Type "neodos"
Enter
Wait+Screen /NEO-DOS/
Sleep 3.2s

# Dismiss prompt overlay and run organic figure-8 pointer sweep across the rain
Type "m"
Sleep 250ms
Type "x"
Sleep 5.5s
Type "q"
Sleep 250ms

Hide
Type "clear"
Enter
Sleep 200ms
Show

# Act 2: 3D Braille Renderer
Type "3d-renderer"
Enter
Wait+Screen /Torus/
Sleep 1.6s

# Spring zoom in on spinning Torus
Type "+"
Sleep 350ms
Type "+"
Sleep 1.1s

# Switch to Cube and Octahedron, toggle point cloud
Type "2"
Sleep 1.2s
Type "3"
Sleep 1.0s
Type "w"
Sleep 1.1s

# Switch back to wireframe, show low-poly Bunny zoomed out
Type "w"
Type "4"
Type "-"
Sleep 200ms
Type "-"
Sleep 200ms
Type "-"
Sleep 200ms
Type "-"
Sleep 2.4s
Type "q"
Sleep 250ms

Hide
Type "clear"
Enter
Sleep 200ms
Show

# Act 3: Explorer (1.png -> main.go text file -> 2.png)
Type "explorer /tmp/construct"
Enter
Wait+Screen /capture_4b8e\.png/
Sleep 1.1s

# Slide SplitPane divider to scale first image
Type@60ms "]]]]]]]]]]"
Sleep 500ms
Type@60ms "[[[[[[[[[["
Sleep 500ms

# Move down to main.go, focus editor, make a live edit & save
Down 1
Enter
Wait+Screen /construct online/
Sleep 500ms
Alt+l
Down 6
Tab
Type "// There is no spoon"
Sleep 450ms
Ctrl+S
Sleep 550ms
Alt+h

# Move down to second image and slide divider again
Down 1
Enter
Wait+Screen /snapshot_9f2c\.png/
Sleep 1.1s
Type@60ms "]]]]]]]]]]"
Sleep 500ms
Type@60ms "[[[[[[[[[["
Sleep 700ms

Ctrl+Q
Sleep 350ms
