. "$(dirname "$0")/stage.sh"
brief search "Speed up search" "Search answers in 50 ms on main." implementation "Raise the limit"
cwd=$(claim S01 trooper-search-1)
echo 'limit = 50' >"$cwd/search.conf"
finish "$cwd" S01 "Raise the limit" trooper-search-1
look() { pull '{"Number":7,"Title":"Speed up search","State":"'"${4:-open}"'","Merged":'"${5:-false}"',"Head":"'"$1"'","Mergeable":'"$2"',"Checks":{"CI result":"'"$3"'"},"Labels":['"${6:-}"']}'; }
look a1 null ""
[ -z "${ASK:-}" ] || mission --as captain-search ask app/search --text "Please merge pull request 7." --to commander >/dev/null
echo ready
[ "${1:-}" = play ] || exit 0
(
	sleep "${2:-9}"
	git checkout -q main && echo 'limit = 20' >search.conf && git commit -qam "Change the limit on main" && git push -q origin main
	look a1 false success
	sleep 6
	mission --as captain-search fix app/search --text "Take main in and keep the limit of 50" >/dev/null
	cwd=$(claim S02 trooper-search-2)
	sleep 6
	(cd "$cwd" && git fetch -q origin && { git merge -q origin/main || true; } && echo 'limit = 50' >search.conf)
	finish "$cwd" S02 "Take main in and keep the limit of 50" trooper-search-2
	look b2 true ""
	sleep 5
	look b2 true success open false '"queue"'
	sleep 5
	look b2 true success closed true
) >"$stage/story.log" 2>&1 &
