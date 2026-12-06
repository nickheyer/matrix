# Matrix 3D Braille Renderer — VHS Demo Tape
# Render with: vhs docs/demos/3d-braille.tape

Output docs/demos/3d-braille.gif

Set Shell "bash"
Set FontSize 14
Set Width 1200
Set Height 740
Set Theme "TokyoNight"
Set Padding 12
Set TypingSpeed 60ms

Hide
Type "go build -o /tmp/matrix-3d ./examples/3d-braille-renderer && clear"
Enter
Wait+Screen /$/
Show

Type "/tmp/matrix-3d"
Enter
Sleep 1.8s

# Spring zoom in on spinning Torus
Type "+"
Sleep 400ms
Type "+"
Sleep 1.2s

# Switch to Cube and Octahedron, toggle point cloud
Type "2"
Sleep 1.4s
Type "3"
Sleep 1.2s
Type "w"
Sleep 1.2s

Type "q"
Sleep 300ms
