#!/usr/bin/env bash
set -euo pipefail
bash tapes/drive/fixtures/decision-mission.sh decisions
mission ask sandbox/decisions S01 --as captain-decisions --text "Which checks gate the merge?" --option "go test" --option tapes --option "a review" --multi >/dev/null
mission ask sandbox/decisions S01 --as captain-decisions --text "Where should options live?" --option Labels --option "JSON body" --recommend 2 >/dev/null
mission post general "Welcome to the bridge." --as commander >/dev/null
mission post general $'Ready to merge. Run these first:\n\n~~~bash\ngo build ./...\n~~~\n~~~bash\ngo test ./...\n~~~\n~~~bash\ngit push --force-with-lease\n~~~' --as captain-demo >/dev/null
