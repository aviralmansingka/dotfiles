REPO=${VERIFY_REPO:-aviralmansingka/vault}
H=synctest/sync-check-4
issue() { mission steps $H --record --json | grep -oE "github.com/$REPO/issues/[0-9]+" | head -1 | grep -oE '[0-9]+$'; }
brief() {
	local f; f=$(mktemp)
	printf -- '---\ntitle: %s\ngoal: %s\nkind: research\nsteps:\n- title: Try it\n---\nTemporary issue made to test mission tracker sync. It will be closed.\n' "$2" "$3" >"$f"
	mission define "$1" --file "$f"; rm -f "$f"
}
goal() {
	local n body; n=$(issue); body=$(gh api "repos/$REPO/issues/$n" --jq .body)
	gh api -X PATCH "repos/$REPO/issues/$n" -f body="${body/"$1"/$2}" --jq .number
}
say() { gh api "repos/$REPO/issues/$(issue)/comments" -f body="$1" --jq .html_url; }
shown() { gh api "repos/$REPO/issues/$(issue)" --jq .body; }
notes() { gh api "repos/$REPO/issues/$(issue)/comments" --jq '.[].body'; }
