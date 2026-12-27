Output tapes/out/typing-phone.gif
Set Width 560
Set Height 900
Source tapes/shortcuts/setup.tape
Env MISSION_HOLOTABLE_MOTION "on"

Type `bash tapes/drive/fixtures/typing.sh; clear; mission holotable`
Enter
Wait+Screen@15s /[?] help|≡/
Sleep 700ms
Type "g"
Sleep 200ms
Type "c"
Sleep 500ms
Enter
Wait+Screen@10s /Ready for review/
Show
Wait+Screen@15s /trooper-docs-1/
Sleep 1500ms
Screenshot tapes/out/typing-phone.png
Wait+Screen@10s /judge-docs-2/
Sleep 1500ms
Screenshot tapes/out/typing-phone-many.png
Wait+Screen@15s /Reviewed/
Sleep 6s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
