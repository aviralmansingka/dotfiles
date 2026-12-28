. "$(dirname "$0")/stage.sh"
brief search "Build the new index" "The new index is on main." implementation "Build it"
brief adopt "Adopt the new index" "Search uses the new index." research "Switch search over"
pull '{"Number":7,"Title":"Build the new index","State":"open","Head":"a1"}'
mission repo add plain --checkout "$stage/app" --tracker none >/dev/null
mission start app/adopt --as general >/dev/null
printf 'harness: none\n' >"$stage/config/mission/dispatch.yaml"
nohup mission dispatch >"$stage/dispatch.log" 2>&1 &
echo $! >"$stage/dispatch.pid"
mission park app/adopt --on https://github.com/acme/app/pull/7 --note "needs the new index" --check-every 5m --as captain-adopt >/dev/null
sleep "${1:-290}"
echo '{"Number":7,"Title":"Build the new index","State":"closed","Merged":true,"Head":"a1"}' >"$stage/pull"
echo ready
