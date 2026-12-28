Output tapes/out/touch-inbox.gif
Source tapes/touch/setup.tape

Type `export sandbox; bash tapes/touch/inbox.sh; clear; bash tapes/touch/play.sh inbox`
Enter
Wait+Screen@20s /Message #/
Show
Wait+Screen@120s /all steps done|exit [0-9]/
Hide
Wait+Screen@20s /exit [0-9]/
Type `tmux -S $sandbox/touch.sock kill-server 2>/dev/null; cd /; rm -rf $sandbox; clear`
Enter
