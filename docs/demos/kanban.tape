# Matrix Kanban Board — VHS Demo Tape
# Render with: vhs docs/demos/kanban.tape

Output docs/demos/kanban.gif

Set Shell "bash"
Set FontSize 14
Set Width 1280
Set Height 760
Set Theme "TokyoNight"
Set Padding 12
Set TypingSpeed 55ms

Hide
Type "go build -o /tmp/matrix-kanban ./examples/kanban && clear"
Enter
Wait+Screen /$/
Show

Type "/tmp/matrix-kanban"
Enter
Sleep 1.0s

# Move card right with Shift+L, jump chords with gg / G
Type "L"
Sleep 700ms
Type "gg"
Sleep 500ms
Type "G"
Sleep 500ms

# Create a new card via modal
Type "n"
Sleep 400ms
Type "Launch Matrix v0.2"
Sleep 300ms
Enter
Sleep 800ms

# Open auto-generated keymap help modal
Type "?"
Sleep 1.2s
Escape
Sleep 400ms

Type "q"
Sleep 300ms
