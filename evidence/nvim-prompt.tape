Output evidence/nvim-prompt.gif
Output evidence/nvim-prompt.mp4
Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Padding 14
Set Theme "GruvboxDark"
Set TypingSpeed 55ms
Hide
Type "clear; ./evidence/start 2>/tmp/nvim-prompt.err"
Enter
Wait+Screen@40s /tok\/s/
Sleep 2s
Show
Screenshot evidence/01-plain-start.png
Type "/nvim-ed"
Sleep 1s
Enter
Wait+Screen@20s /INSERT/
Sleep 1500ms
Type "# Fix the parser"
Ctrl+J
Type "- keep teh **old** flags"
Sleep 500ms
Escape
Sleep 700ms
Type "0wwcw"
Type "the"
Escape
Sleep 700ms
Type "V"
Sleep 900ms
Screenshot evidence/02-visual-mode.png
Escape
Sleep 300ms
Type ":s/old/new"
Sleep 900ms
Screenshot evidence/03-command-line.png
Enter
Sleep 900ms
Enter
Wait+Screen@10s /Received/
Sleep 1500ms
Screenshot evidence/04-sent.png
Type "/mo"
Sleep 1200ms
Screenshot evidence/05-slash-menu.png
Enter
Sleep 1500ms
Screenshot evidence/06-model-selector.png
Escape
Sleep 700ms
Type "read @AGENTS"
Sleep 1500ms
Screenshot evidence/07-file-menu.png
Tab
Sleep 1s
Escape
Sleep 300ms
Type "dd"
Sleep 300ms
Type "i"
Type "ask me a colour"
Enter
Type "a draft typed meanwhile"
Wait+Screen@10s /Which colour/
Sleep 1s
Screenshot evidence/08-question.png
Down
Sleep 500ms
Enter
Wait+Screen@10s /have your answer/
Sleep 1s
Screenshot evidence/09-draft-kept.png
Escape
Sleep 400ms
Type ":q"
Sleep 400ms
Enter
Sleep 1500ms
Screenshot evidence/10-quit-restores.png
Ctrl+C
Sleep 300ms
Type "!ls"
Sleep 1s
