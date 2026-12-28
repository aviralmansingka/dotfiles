Output tapes/out/chats.gif
Set Width 1200
Set Height 640
Source tapes/shortcuts/setup.tape

Type `source tapes/comms/chats.sh; PS1='$ '; clear`
Enter
Sleep 1500ms
Show
Type `mission post comms/mission-control "is the canary green?" >/dev/null`
Enter
Sleep 600ms
Type `mission post comms/vault "anything running?" >/dev/null`
Enter
Sleep 600ms
Type `mission dispatch --once &>/dev/null`
Enter
Sleep 2500ms
Type `chat comms/mission-control; chat comms/vault`
Enter
Sleep 5s
Hide
Type `cd /; rm -rf $sandbox; clear`
Enter
