Output tapes/out/keys-decisions.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Type `mission actors register --as ""`
Enter
Type `mkdir -p "$sandbox/repo" && git init -q "$sandbox/repo" && mission repo add sandbox --checkout "$sandbox/repo" --tracker none >/dev/null`
Enter
Type `printf '%s\n' '---' 'title: Decisions' 'kind: research' 'goal: Settle where decisions keep their options' 'steps:' '    - {id: S01, title: Pick the storage, acceptance: "notes/storage.md names the choice"}' '---' 'Decisions.' >"$sandbox/brief.md"`
Enter
Type `mission define sandbox/decisions --file "$sandbox/brief.md" >/dev/null`
Enter
Type `mission claim sandbox/decisions/S01 --as captain-decisions --agent codex >/dev/null`
Enter
Type `mission ask sandbox/decisions S01 --as captain-decisions --text "Where should a decision keep its options?" --option "Labels on the post; flat k=v, one per option" --option "A JSON body; one typed field" --option "A sidecar file; off the bus" --recommend 1 >/dev/null`
Enter
Type `mission ask sandbox/decisions S01 --as captain-decisions --text "Which checks gate the merge?" --option "go test ./...; about 90s" --option "holo-drive tapes; about 4m" --option "nix flake check; slow on a cold store" --multi --recommend 1 >/dev/null`
Enter
Type `mission ask sandbox/decisions S01 --as captain-decisions --text "What should the empty Decisions view say?" >/dev/null`
Enter
Type `clear; mission holotable`
Enter
Wait+Screen@15s /[?] help|≡/
Sleep 500ms

Type "g"
Sleep 200ms
Type "d"
Wait+Screen@10s /3 waiting/
Sleep 300ms
Show
Sleep 1200ms
Type "2"
Sleep 1200ms
Type " "
Sleep 2600ms
Escape
Sleep 900ms
Enter
Sleep 1600ms
Type "1"
Sleep 500ms
Type "2"
Sleep 1200ms
Enter
Sleep 1600ms
Type "Nothing waits on you."
Sleep 1200ms
Enter
Sleep 1800ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
