Output tapes/out/touch-decisions.gif
Source tapes/touch/setup.tape

Type `export sandbox; bash tapes/touch/seed.sh; clear; bash tapes/touch/play.sh decisions`
Enter
Wait+Screen@20s /Ready to merge/
Show
Wait+Screen@120s /all steps done|exit [0-9]/
Hide
Wait+Screen@20s /exit [0-9]/
Type `tmux -S $sandbox/touch.sock kill-server 2>/dev/null; cd /; rm -rf $sandbox; clear`
Enter
