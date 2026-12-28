#!/usr/bin/env bash
# Paths: scripts/deploy scripts/test-deploy.sh
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEPLOY="$REPO/scripts/deploy"
TMP="$(mktemp -d)"
REAL_PATH="$PATH"
BIN="$TMP/fakes/bin"
mkdir -p "$BIN"
trap 'rm -rf "$TMP"' EXIT

PASS=0
FAIL=0
pass() { echo "PASS $1"; PASS=$((PASS + 1)); }
fail() { echo "FAIL $1: ${2:-}"; FAIL=$((FAIL + 1)); }

cat >"$BIN/go" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
printf 'cwd=%s args=%s\n' "$PWD" "$*" >>"$FAKE_DIR/go.log"
printf 'go %s\n' "$*" >>"$FAKE_DIR/order.log"
if [ -f "$FAKE_DIR/go-block" ]; then
  touch "$FAKE_DIR/go-started"
  while [ -f "$FAKE_DIR/go-block" ]; do sleep 0.05; done
fi
if [ -f "$FAKE_DIR/go-fail" ]; then exit 1; fi
out=""
ldflags=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-o" ]; then out="$arg"; fi
  if [ "$prev" = "-ldflags" ]; then ldflags="$arg"; fi
  prev="$arg"
done
[ -n "$out" ] || exit 2
rev="$(printf '%s' "$ldflags" | sed -n 's/.*main\.buildRevision=\([0-9a-f]*\).*/\1/p')"
at="$(printf '%s' "$ldflags" | sed -n 's/.*main\.buildTime=\([^ ]*\).*/\1/p')"
cat >"$out" <<PYBIN
#!/usr/bin/env python3
import os, sqlite3, sys
args = sys.argv[1:]
fd = os.environ.get("FAKE_DIR", "")
rev = "$rev"
at = "$at"
def order(line):
    if fd:
        with open(os.path.join(fd, "order.log"), "a") as f:
            f.write(line + "\n")
if "--version" in args:
    order("new-mission --version " + rev)
    if fd and os.path.exists(os.path.join(fd, "wrong-version")):
        rev = "0000000000000000000000000000000000000000"
    print("mission unknown rev %s time %s" % (rev, at))
    sys.exit(0)
bus = os.environ.get("MISSION_BUS", "")
if bus:
    order("new-mission migration " + bus)
    if fd and os.path.exists(os.path.join(fd, "migrate-fail")):
        sys.exit(1)
    target = 0
    if fd and os.path.exists(os.path.join(fd, "migrate-to")):
        target = int(open(os.path.join(fd, "migrate-to")).read().strip())
    if target:
        c = sqlite3.connect(bus)
        c.execute("UPDATE schema_version SET version=?", (target,))
        try:
            c.execute("INSERT INTO notes(x) VALUES ('migrated')")
        except Exception:
            pass
        c.commit()
        c.close()
    sys.exit(0)
order("new-mission " + " ".join(args))
print("ok")
PYBIN
chmod 755 "$out"
STUB
chmod +x "$BIN/go"

cat >"$BIN/home-manager" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
case "${1:-}" in
build)
  printf 'build %s\n' "$*" >>"$FAKE_DIR/hm.log"
  printf 'hm build %s\n' "$*" >>"$FAKE_DIR/order.log"
  if [ -f "$FAKE_DIR/hm-fail" ]; then exit 1; fi
  result="${FAKE_HD_RESULT:-}"
  if [ -z "$result" ] && [ -f "$FAKE_DIR/build-result" ]; then result="$(cat "$FAKE_DIR/build-result")"; fi
  if [ -z "$result" ]; then result="$FAKE_DIR/nixstore/new-generation"; fi
  mkdir -p "$(dirname "$result")"
  rm -f result
  ln -s "$result" result
  ;;
generations)
  printf '2026-12-27 10:00 : id 42 -> %s\n' "$(cat "$FAKE_DIR/current-generation")"
  ;;
switch)
  printf 'switch %s\n' "$*" >>"$FAKE_DIR/hm.log"
  printf 'hm switch %s\n' "$*" >>"$FAKE_DIR/order.log"
  if [ -f "$FAKE_DIR/hm-switch-fail" ]; then exit 1; fi
  printf '%s\n' "$FAKE_DIR/nixstore/new-generation" >"$FAKE_DIR/current-generation"
  ;;
*)
  exit 2
  ;;
esac
STUB
chmod +x "$BIN/home-manager"

cat >"$BIN/gh" <<'STUB'
#!/usr/bin/env python3
import json, os, re, sys
args = sys.argv[1:]
with open(os.path.join(os.environ["FAKE_DIR"], "gh.log"), "a") as log:
    log.write(json.dumps(args) + "\n")
joined = " ".join(args)
match = re.search(r"commits/([0-9a-f]{40})/check-runs", joined)
if not match:
    sys.exit(2)
path = os.path.join(os.environ["FAKE_DIR"], "gh.json")
data = {}
if os.path.exists(path):
    with open(path) as f:
        data = json.load(f)
print(json.dumps({"check_runs": data.get(match.group(1), [])}))
STUB
chmod +x "$BIN/gh"

cat >"$BIN/mission" <<'STUB'
#!/usr/bin/env python3
import json, os, sqlite3, sys
args = sys.argv[1:]
fd = os.environ["FAKE_DIR"]
with open(os.path.join(fd, "mission.log"), "a") as log:
    log.write(json.dumps(args) + "\n")
with open(os.path.join(fd, "order.log"), "a") as log:
    log.write("mission " + " ".join(args) + "\n")
def read_int(name):
    path = os.path.join(fd, name)
    if not os.path.exists(path):
        return 0
    try:
        return int(open(path).read().strip())
    except Exception:
        return 0
if "read" in args:
    path = os.path.join(fd, "reports.json")
    messages = []
    if os.path.exists(path):
        with open(path) as f:
            messages = json.load(f)
    print(json.dumps({"ok": True, "data": {"messages": messages}}))
elif "whoami" in args:
    print(json.dumps({"ok": True, "data": {"actor": os.environ.get("FAKE_HUMAN", "aviral")}}))
elif "doctor" in args:
    count = read_int("doctor-count") + 1
    open(os.path.join(fd, "doctor-count"), "w").write(str(count))
    bus = os.environ.get("FAKE_BUS", "")
    if os.path.exists(os.path.join(fd, "bus-bump")) and count == 2 and bus:
        try:
            c = sqlite3.connect(bus)
            c.execute("INSERT INTO notes(x) VALUES ('during')")
            c.commit()
            c.close()
        except Exception:
            pass
    fail_at = read_int("doctor-fail-at")
    fail_from = read_int("doctor-fail-from")
    tracker_at = read_int("tracker-fail-at")
    checks = [
        {"name": "bus", "ok": True, "detail": "ok"},
        {"name": "post", "ok": not (fail_at and count == fail_at) and not (fail_from and count >= fail_from), "detail": "ok"},
        {"name": "trackers", "ok": not (tracker_at and count == tracker_at), "detail": "ok"},
    ]
    print(json.dumps({"ok": True, "data": {"checks": checks}}))
elif "dispatch" in args and "--running" in args and os.path.exists(os.path.join(fd, "turns-unsupported")):
    print(json.dumps({"ok": False, "error": {"code": "usage", "message": "unknown flag --running"}}))
    sys.exit(2)
elif "dispatch" in args and "--running" in args:
    path = os.path.join(fd, "turns")
    remaining = read_int("turns")
    jobs = []
    if remaining > 0:
        open(path, "w").write(str(remaining - 1))
        jobs = [{"id": 1, "actor": "aviral/trooper", "state": "running"}]
    print(json.dumps({"ok": True, "data": {"jobs": jobs}}))
else:
    print(json.dumps({"ok": True, "data": {}}))
STUB
chmod +x "$BIN/mission"

cat >"$BIN/systemctl" <<'STUB'
#!/usr/bin/env python3
import os, sqlite3, sys
args = sys.argv[1:]
fd = os.environ["FAKE_DIR"]
log = " ".join(args)
with open(os.path.join(fd, "systemctl.log"), "a") as f:
    f.write(log + "\n")
with open(os.path.join(fd, "order.log"), "a") as f:
    f.write("systemctl " + log + "\n")
rest = [a for a in args if a not in ("--user", "-q", "--quiet")]
if not rest:
    sys.exit(0)
action, units = rest[0], rest[1:]
udir = os.path.join(fd, "units")
os.makedirs(udir, exist_ok=True)
def state(u):
    p = os.path.join(udir, u)
    return open(p).read().strip() if os.path.exists(p) else "inactive"
def put(u, v):
    open(os.path.join(udir, u), "w").write(v)
if action == "is-active":
    ok = True
    for u in units:
        st = state(u)
        print(st)
        if st != "active":
            ok = False
    sys.exit(0 if ok else 3)
if action == "stop":
    for u in units:
        put(u, "inactive")
    sys.exit(0)
if action == "start":
    failfile = os.path.join(fd, "start-fail")
    failunits = open(failfile).read().split() if os.path.exists(failfile) else []
    countfile = os.path.join(fd, "start-fail-count")
    remaining = 0
    if os.path.exists(countfile):
        try:
            remaining = int(open(countfile).read().strip())
        except Exception:
            remaining = 0
    new_binary = False
    live = os.path.join(os.environ.get("HOME", ""), ".local", "bin", "mission")
    if os.path.exists(live):
        try:
            new_binary = "new-mission" in open(live, errors="ignore").read()
        except Exception:
            new_binary = False
    for u in units:
        if u in failunits and remaining > 0:
            remaining -= 1
            put(u, "failed")
            continue
        put(u, "active")
        if u == "mission-serve.service" and new_binary and os.environ.get("FAKE_BUS"):
            targetfile = os.path.join(fd, "migrate-to")
            if os.path.exists(targetfile):
                target = int(open(targetfile).read().strip())
                try:
                    c = sqlite3.connect(os.environ["FAKE_BUS"])
                    c.execute("UPDATE schema_version SET version=?", (target,))
                    c.execute("INSERT INTO notes(x) VALUES ('migrated')")
                    c.commit()
                    c.close()
                except Exception:
                    pass
    if os.path.exists(countfile):
        if remaining > 0:
            open(countfile, "w").write(str(remaining))
        else:
            os.remove(countfile)
    sys.exit(0)
sys.exit(0)
STUB
chmod +x "$BIN/systemctl"

cat >"$BIN/rex" <<'STUB'
#!/usr/bin/env python3
import os, sys
fd = os.environ["FAKE_DIR"]
args = sys.argv[1:]
with open(os.path.join(fd, "order.log"), "a") as f:
    f.write("rex " + " ".join(args) + "\n")
if args[:2] == ["server", "status"]:
    path = os.path.join(fd, "rex.pid")
    pid = open(path).read().strip() if os.path.exists(path) else "111"
    print("pid: %s\nversion: 1.0.0" % pid)
sys.exit(0)
STUB
chmod +x "$BIN/rex"

cat >"$BIN/bao" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
printf 'bao %s\n' "$*" >>"$FAKE_DIR/order.log"
if [ "${1:-}" = status ]; then
  sealed="$(cat "$FAKE_DIR/openbao-sealed" 2>/dev/null || printf false)"
  printf '%s\n' "$sealed"
fi
exit 0
STUB
chmod +x "$BIN/bao"

cat >"$BIN/npm" <<'STUB'
#!/usr/bin/env python3
import os, sys
fd = os.environ["FAKE_DIR"]
line = "npm " + os.getcwd() + " " + " ".join(sys.argv[1:])
with open(os.path.join(fd, "npm.log"), "a") as f:
    f.write(line + "\n")
with open(os.path.join(fd, "order.log"), "a") as f:
    f.write(line + "\n")
sys.exit(0)
STUB
chmod +x "$BIN/npm"

cat >"$BIN/sudo" <<'STUB'
#!/usr/bin/env bash
printf 'sudo %s\n' "$*" >>"$FAKE_DIR/sudo.log"
exit 1
STUB
chmod +x "$BIN/sudo"

setup_case() {
  ROOT="$TMP/$1"
  FAKE_DIR="$ROOT/fake"
  mkdir -p "$FAKE_DIR/nixstore/old-generation/bin" "$FAKE_DIR/nixstore/new-generation/bin" "$FAKE_DIR/units"
  printf '111\n' >"$FAKE_DIR/rex.pid"
  printf 'false\n' >"$FAKE_DIR/openbao-sealed"
  : >"$FAKE_DIR/nixstore/rex-bin"
  ln -sf "$FAKE_DIR/nixstore/rex-bin" "$FAKE_DIR/nixstore/old-generation/bin/rex"
  ln -sf "$FAKE_DIR/nixstore/rex-bin" "$FAKE_DIR/nixstore/new-generation/bin/rex"
  printf '%s\n' "$FAKE_DIR/nixstore/old-generation" >"$FAKE_DIR/current-generation"
  cat >"$FAKE_DIR/nixstore/old-generation/activate" <<ACT
#!/usr/bin/env bash
printf 'activate %s\n' "$FAKE_DIR/nixstore/old-generation" >>"$FAKE_DIR/order.log"
printf '%s\n' "$FAKE_DIR/nixstore/old-generation" >"$FAKE_DIR/current-generation"
ACT
  chmod +x "$FAKE_DIR/nixstore/old-generation/activate"
  for u in mission-dispatch-commander.service mission-slack.service mission-serve.service mission-backup.service mission-backup-files.timer; do
    printf 'active\n' >"$FAKE_DIR/units/$u"
  done
  for role in homelab devbox; do
    mkdir -p "$ROOT/home-$role/.config/fleet" "$ROOT/home-$role/.config/git" "$ROOT/home-$role/.local/bin"
    printf '%s\n' "$role" >"$ROOT/home-$role/.config/fleet/profile"
    printf '[include]\n\tpath = ssh-rewrite\n' >"$ROOT/home-$role/.config/git/config"
    printf '[url "%s/no-such-ssh-remote/"]\n\tinsteadOf = %s/remote.git\n' "$ROOT" "$ROOT" >"$ROOT/home-$role/.config/git/ssh-rewrite"
  done
  git init -q --bare "$ROOT/remote.git"
  git init -q -b main "$ROOT/seed"
  git -C "$ROOT/seed" config user.email test@example.com
  git -C "$ROOT/seed" config user.name Test
  mkdir -p "$ROOT/seed/scripts" "$ROOT/seed/go/mission" "$ROOT/seed/pi/.pi/agent/extensions/web-fetch" "$ROOT/seed/nix/services"
  cp "$REPO/scripts/switch" "$ROOT/seed/scripts/switch"
  chmod +x "$ROOT/seed/scripts/switch"
  printf 'package main\nfunc main() {}\n' >"$ROOT/seed/go/mission/main.go"
  printf '{}\n' >"$ROOT/seed/pi/.pi/agent/extensions/web-fetch/package-lock.json"
  printf '{}\n' >"$ROOT/seed/nix/services/openbao-host-shared.json"
  printf 'base\n' >"$ROOT/seed/README.md"
  git -C "$ROOT/seed" add -A
  git -C "$ROOT/seed" commit -qm base
  BASE="$(git -C "$ROOT/seed" rev-parse HEAD)"
  git -C "$ROOT/seed" remote add origin "$ROOT/remote.git"
  git -C "$ROOT/seed" push -q origin main
  git clone -q -b main "$ROOT/remote.git" "$ROOT/checkout"
  git -C "$ROOT/checkout" config user.email test@example.com
  git -C "$ROOT/checkout" config user.name Test
  for role in homelab devbox; do
    cat >"$ROOT/home-$role/.local/bin/mission" <<OLD
#!/usr/bin/env python3
import os, sqlite3, sys
BASE = "$BASE"
fd = os.environ.get("FAKE_DIR", "")
if fd:
    with open(os.path.join(fd, "order.log"), "a") as f:
        f.write("old-mission " + " ".join(sys.argv[1:]) + "\n")
if "--version" in sys.argv[1:]:
    print("mission unknown rev %s time 2026-12-27T00:00:00Z" % BASE)
    sys.exit(0)
bus = os.environ.get("MISSION_BUS", "")
if bus:
    try:
        c = sqlite3.connect(bus)
        v = c.execute("SELECT COALESCE(MAX(version),0) FROM schema_version").fetchone()[0]
    except Exception:
        sys.exit(1)
    sys.exit(0 if v <= 1 else 1)
sys.exit(0)
OLD
    chmod +x "$ROOT/home-$role/.local/bin/mission"
    cp "$ROOT/home-$role/.local/bin/mission" "$ROOT/orig-mission-$role"
  done
  mkdir -p "$ROOT/home-homelab/.local/state/mission"
  python3 - "$ROOT/home-homelab/.local/state/mission/bus.db" <<BUSPY
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE schema_version(version INTEGER NOT NULL, applied_at TEXT NOT NULL)")
c.execute("INSERT INTO schema_version VALUES (1, '2026-12-26T00:00:00Z')")
c.execute("CREATE TABLE notes(x TEXT)")
c.execute("INSERT INTO notes VALUES ('before')")
c.commit()
c.close()
BUSPY
}

add_commit() {
  local message="$1" file="$2"
  printf '%s\n' "$message" >>"$ROOT/seed/$file"
  git -C "$ROOT/seed" add -A
  git -C "$ROOT/seed" commit -qm "$message"
  git -C "$ROOT/seed" push -q origin main
  git -C "$ROOT/seed" rev-parse HEAD
}

set_check() {
  python3 - "$FAKE_DIR/gh.json" "$1" "$2" "$3" "$4" "${5:-CI result}" <<'PY'
import json, os, sys
path, sha, status, conclusion, pr_count, name = sys.argv[1:7]
data = {}
if os.path.exists(path):
    with open(path) as f:
        data = json.load(f)
prs = [{"number": 1}] if int(pr_count) > 0 else []
data.setdefault(sha, []).append({
    "name": name,
    "status": status,
    "conclusion": conclusion,
    "pull_requests": prs,
})
with open(path, "w") as f:
    json.dump(data, f)
PY
}

clear_checks() { rm -f "$FAKE_DIR/gh.json"; }

add_report() {
  python3 - "$FAKE_DIR/reports.json" "$1" "$2" "$3" "$4" <<'PY'
import json, os, sys
path, ident, result, commit, machine = sys.argv[1:6]
messages = []
if os.path.exists(path):
    with open(path) as f:
        messages = json.load(f)
labels = {"kind": "deploy", "machine": machine, "result": result}
if commit != "-":
    labels["commit"] = commit
messages.append({
    "id": int(ident),
    "text": "deploy report on " + machine + " result " + result + " " + commit,
    "labels": labels,
})
with open(path, "w") as f:
    json.dump(messages, f)
PY
}

deploy_with() {
  local role="$1" out="$2" err="$3"
  shift 3
  env HOME="$ROOT/home-$role" MISSION_USER=aviral DEPLOY_ROLE="$role" DEPLOY_REPO="$ROOT/checkout" \
    DEPLOY_REMOTE=origin DEPLOY_BRANCH=main DEPLOY_STATE_DIR="$ROOT/state-$role" \
    DEPLOY_BUS_CHANNEL=deploys DEPLOY_GH=gh DEPLOY_GO=go DEPLOY_MISSION=mission \
    DEPLOY_HOME_MANAGER=home-manager DEPLOY_SYSTEMCTL=systemctl DEPLOY_REX=rex \
    DEPLOY_BAO=bao DEPLOY_NPM=npm DEPLOY_MISSION_BIN="$ROOT/home-$role/.local/bin/mission" \
    DEPLOY_BUS="$ROOT/home-$role/.local/state/mission/bus.db" \
    DEPLOY_TURN_WAIT_SECONDS="${TEST_TURN_WAIT:-900}" DEPLOY_TURN_POLL_SECONDS="${TEST_TURN_POLL:-0.05}" \
    DEPLOY_HEALTH_WAIT_SECONDS="${TEST_HEALTH_WAIT:-0}" DEPLOY_HEALTH_POLL_SECONDS=0.05 \
    DEPLOY_UNITS="${TEST_DEPLOY_UNITS:-}" \
    PATH="$BIN:$REAL_PATH" FAKE_DIR="$FAKE_DIR" FAKE_BUS="$ROOT/home-$role/.local/state/mission/bus.db" \
    "$DEPLOY" "$@" >"$out" 2>"$err"
}

run_deploy() {
  local role="$1"
  shift
  deploy_with "$role" "$ROOT/out" "$ROOT/err" "$@"
  RC=$?
}

count_go() {
  if [ -f "$FAKE_DIR/go.log" ]; then wc -l <"$FAKE_DIR/go.log" | tr -d ' '; else echo 0; fi
}

count_posts() {
  if [ -f "$FAKE_DIR/mission.log" ]; then grep -c '"post"' "$FAKE_DIR/mission.log" || true; else echo 0; fi
}

binary_untouched() { cmp -s "$ROOT/home-$1/.local/bin/mission" "$ROOT/orig-mission-$1"; }

live_version() { "$ROOT/home-$1/.local/bin/mission" --version 2>/dev/null || true; }

last_post() {
  python3 - "$FAKE_DIR/mission.log" <<'PY'
import json, sys
lines = [json.loads(l) for l in open(sys.argv[1])]
posts = [a for a in lines if "post" in a]
print(json.dumps(posts[-1]) if posts else "")
PY
}

has_post_label() {
  last_post | grep -q -- "$1"
}

post_text_has() {
  last_post | python3 -c '
import json, sys
text = sys.argv[1]
post = json.loads(sys.stdin.read() or "null") or []
print("yes" if any(text in str(a) for a in post) else "no")
' "$1"
}

svc_units_allowed() {
  local allowed="$1"
  python3 - "$FAKE_DIR/systemctl.log" "$allowed" <<'PY'
import sys
allowed = set(sys.argv[2].split())
lines = [l.strip() for l in open(sys.argv[1])] if __import__("os").path.exists(sys.argv[1]) else []
bad = []
for line in lines:
    parts = [p for p in line.split() if p not in ("--user", "-q", "--quiet")]
    if not parts:
        continue
    action, units = parts[0], parts[1:]
    if action not in ("is-active", "stop", "start"):
        bad.append(line)
        continue
    for u in units:
        if u not in allowed:
            bad.append(line)
print("; ".join(bad))
PY
}

test_green_build() {
  setup_case green
  local c1
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  local t="homelab picks green commit and builds in its own worktree"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif ! grep -q "built $c1" "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif ! grep -q 'mission changed: yes' "$ROOT/out"; then
    fail "$t" "missing mission changed note: $(cat "$ROOT/out")"
  elif ! grep -q 'profile changed: yes' "$ROOT/out"; then
    fail "$t" "missing profile changed note: $(cat "$ROOT/out")"
  elif ! grep -q "buildRevision=$c1" "$FAKE_DIR/go.log"; then
    fail "$t" "go log: $(cat "$FAKE_DIR/go.log")"
  elif ! grep -q "build --flake $ROOT/state-homelab/worktrees/$c1#homelab" "$FAKE_DIR/hm.log"; then
    fail "$t" "home-manager log: $(cat "$FAKE_DIR/hm.log")"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$c1" ]; then
    fail "$t" "checkout did not move"
  elif ! live_version homelab | grep -q "$c1"; then
    fail "$t" "live mission binary is not the new one: $(live_version homelab)"
  elif [ ! -x "$ROOT/state-homelab/builds/$c1/mission" ]; then
    fail "$t" "staged mission binary missing"
  elif [ -e "$ROOT/state-homelab/worktrees/$c1" ]; then
    fail "$t" "worktree was not cleaned"
  else
    pass "$t"
  fi
}

test_check_only() {
  setup_case check
  local c1 before
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  git -C "$ROOT/checkout" fetch -q "$ROOT/remote.git" "+refs/heads/main:refs/remotes/origin/main"
  before="$(git -C "$ROOT/checkout" rev-parse HEAD)"
  run_deploy homelab --check
  local t="--check prints the plan and changes nothing"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif ! grep -q "would build $c1" "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif ! grep -q 'mission changed: yes' "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif [ -e "$ROOT/state-homelab" ]; then
    fail "$t" "state directory was created"
  elif [ -e "$FAKE_DIR/go.log" ] || [ -e "$FAKE_DIR/hm.log" ] || [ -e "$FAKE_DIR/mission.log" ]; then
    fail "$t" "a build or report ran"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$before" ]; then
    fail "$t" "checkout moved"
  elif ! binary_untouched homelab; then
    fail "$t" "live mission binary changed"
  else
    pass "$t"
  fi
}

test_pending_red() {
  setup_case pendingred
  local c1 c2 c3
  c1="$(add_commit c1 go/mission/main.go)"
  c2="$(add_commit c2 go/mission/main.go)"
  c3="$(add_commit c3 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  set_check "$c2" in_progress "" 0
  set_check "$c3" completed failure 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  local t="pending and red commits are not picked"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$(count_go)" != "1" ]; then
    fail "$t" "go calls: $(cat "$FAKE_DIR/go.log" 2>/dev/null)"
  elif ! grep -q "$c1" "$FAKE_DIR/go.log"; then
    fail "$t" "built wrong commit: $(cat "$FAKE_DIR/go.log")"
  elif grep -q "$c2" "$ROOT/out" || grep -q "$c3" "$ROOT/out"; then
    fail "$t" "picked pending or red: $(cat "$ROOT/out")"
  else
    pass "$t"
  fi
}

test_multiple_green() {
  setup_case multiple
  local c1 c2
  c1="$(add_commit c1 go/mission/main.go)"
  c2="$(add_commit c2 README.md)"
  clear_checks
  set_check "$c1" completed success 0
  set_check "$c2" completed success 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  local t="several merges give one build of the newest green commit"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$(count_go)" != "1" ]; then
    fail "$t" "go calls: $(cat "$FAKE_DIR/go.log" 2>/dev/null)"
  elif ! grep -q "buildRevision=$c2" "$FAKE_DIR/go.log"; then
    fail "$t" "built: $(cat "$FAKE_DIR/go.log")"
  elif grep -q "buildRevision=$c1" "$FAKE_DIR/go.log"; then
    fail "$t" "built older commit too: $(cat "$FAKE_DIR/go.log")"
  else
    pass "$t"
  fi
}

test_pr_not_picked() {
  setup_case prnotmain
  local p1 c1
  git -C "$ROOT/seed" checkout -q -b pr
  printf 'pr\n' >>"$ROOT/seed/README.md"
  git -C "$ROOT/seed" add -A
  git -C "$ROOT/seed" commit -qm pr
  p1="$(git -C "$ROOT/seed" rev-parse HEAD)"
  git -C "$ROOT/seed" push -q origin pr
  git -C "$ROOT/seed" checkout -q main
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$p1" completed success 0
  set_check "$c1" completed success 1
  set_check "$c1" in_progress "" 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  local t="commit from a pull request is never picked"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ -e "$FAKE_DIR/go.log" ]; then
    fail "$t" "built a non-main or pending run: $(cat "$FAKE_DIR/go.log")"
  else
    set_check "$c1" completed success 0
    run_deploy homelab
    if [ "$RC" -ne 0 ]; then
      fail "$t" "second run exit $RC: $(cat "$ROOT/err")"
    elif ! grep -q "buildRevision=$c1" "$FAKE_DIR/go.log"; then
      fail "$t" "did not build main commit: $(cat "$FAKE_DIR/go.log")"
    elif grep -q "$p1" "$FAKE_DIR/go.log"; then
      fail "$t" "built PR commit"
    else
      pass "$t"
    fi
  fi
}

test_devbox_wait_build() {
  setup_case devboxwait
  local c1 c2
  c1="$(add_commit c1 go/mission/main.go)"
  c2="$(add_commit c2 README.md)"
  mkdir -p "$ROOT/state-devbox"
  printf '%s\n' "$BASE" >"$ROOT/state-devbox/deployed"
  run_deploy devbox
  local t="devbox waits for a healthy homelab report"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif ! grep -q 'waiting for a healthy homelab report' "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif [ -e "$FAKE_DIR/go.log" ]; then
    fail "$t" "built without a report"
  else
    add_report 1 failed "$c2" homelab
    run_deploy devbox
    if [ -e "$FAKE_DIR/go.log" ]; then
      fail "$t" "built after a failed report"
    else
      add_report 2 ok "$c1" homelab
      run_deploy devbox
      if [ "$RC" -ne 0 ]; then
        fail "$t" "healthy report exit $RC: $(cat "$ROOT/err")"
      elif ! grep -q "buildRevision=$c1" "$FAKE_DIR/go.log"; then
        fail "$t" "did not build reported commit: $(cat "$FAKE_DIR/go.log" 2>/dev/null)"
      else
        pass "$t"
      fi
    fi
  fi
}

test_devbox_refuse() {
  setup_case devboxrefuse
  local p1 c1 c2
  git -C "$ROOT/seed" checkout -q -b pr
  printf 'pr\n' >>"$ROOT/seed/README.md"
  git -C "$ROOT/seed" add -A
  git -C "$ROOT/seed" commit -qm pr
  p1="$(git -C "$ROOT/seed" rev-parse HEAD)"
  git -C "$ROOT/seed" push -q origin pr
  git -C "$ROOT/seed" checkout -q main
  c1="$(add_commit c1 go/mission/main.go)"
  c2="$(add_commit c2 README.md)"
  git -C "$ROOT/checkout" fetch -q "$ROOT/remote.git" "+refs/heads/pr:refs/remotes/origin/pr"
  mkdir -p "$ROOT/state-devbox"
  printf '%s\n' "$BASE" >"$ROOT/state-devbox/deployed"
  add_report 1 ok "$p1" homelab
  run_deploy devbox
  local t="devbox refuses a report not on main"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif ! grep -q "not on main" "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif [ -e "$FAKE_DIR/go.log" ]; then
    fail "$t" "built non-main commit"
  else
    pass "$t"
  fi
  printf '%s\n' "$c2" >"$ROOT/state-devbox/deployed"
  add_report 2 ok "$c1" homelab
  run_deploy devbox
  t="devbox refuses a report older than its own"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif ! grep -q "older than" "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif [ -e "$FAKE_DIR/go.log" ]; then
    fail "$t" "built older commit"
  else
    pass "$t"
  fi
}

test_refusals() {
  setup_case refusals
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  printf 'dirty\n' >>"$ROOT/checkout/scripts/switch"
  run_deploy homelab
  run_deploy homelab
  local t="dirty checkout is refused with one report"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif ! grep -q 'refusing (dirty)' "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif [ "$(count_posts)" != "1" ]; then
    fail "$t" "reports: $(count_posts)"
  elif [ -e "$FAKE_DIR/go.log" ]; then
    fail "$t" "dirty checkout was built"
  elif ! grep -q 'result=refused' "$FAKE_DIR/mission.log"; then
    fail "$t" "report lacks refused label"
  else
    pass "$t"
  fi
  git -C "$ROOT/checkout" checkout -q -- scripts/switch
  local before
  before="$(count_posts)"
  git -C "$ROOT/checkout" checkout -q -b other
  run_deploy homelab
  run_deploy homelab
  t="another branch is refused with one report"
  local after
  after="$(count_posts)"
  if ! grep -q 'refusing (branch:other)' "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif [ "$((after - before))" != "1" ]; then
    fail "$t" "reports added: $((after - before))"
  elif [ -e "$FAKE_DIR/go.log" ]; then
    fail "$t" "another branch was built"
  else
    pass "$t"
  fi
  git -C "$ROOT/checkout" checkout -q main
  before="$(count_posts)"
  printf 'local\n' >>"$ROOT/checkout/README.md"
  git -C "$ROOT/checkout" add README.md
  git -C "$ROOT/checkout" commit -qm local
  local local_sha
  local_sha="$(git -C "$ROOT/checkout" rev-parse HEAD)"
  run_deploy homelab
  run_deploy homelab
  t="local commits are refused with one report"
  after="$(count_posts)"
  if ! grep -q 'refusing (local-commits:' "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif [ "$((after - before))" != "1" ]; then
    fail "$t" "reports added: $((after - before))"
  elif [ -e "$FAKE_DIR/go.log" ]; then
    fail "$t" "local commits were built"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$local_sha" ]; then
    fail "$t" "local commit changed"
  else
    pass "$t"
  fi
}

test_failed_build() {
  setup_case failed
  local c1
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  touch "$FAKE_DIR/go-fail"
  local profile_before
  profile_before="$(cat "$ROOT/home-homelab/.config/fleet/profile")"
  run_deploy homelab
  local t="failed build leaves live things as they were and retries three times"
  if [ "$(count_go)" != "1" ]; then
    fail "$t" "first run go count $(count_go)"
  else
    run_deploy homelab
    run_deploy homelab
    if [ "$(count_go)" != "3" ]; then
      fail "$t" "three runs go count $(count_go)"
    elif [ "$(count_posts)" != "1" ]; then
      fail "$t" "failure reports: $(count_posts)"
    elif ! grep -qxF "$c1" "$ROOT/state-homelab/failed"; then
      fail "$t" "failed file missing commit"
    elif ! binary_untouched homelab; then
      fail "$t" "live binary changed"
    elif [ "$(cat "$ROOT/home-homelab/.config/fleet/profile")" != "$profile_before" ]; then
      fail "$t" "profile changed"
    elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
      fail "$t" "checkout HEAD moved"
    elif [ -n "$(git -C "$ROOT/checkout" status --porcelain)" ]; then
      fail "$t" "checkout status changed"
    elif [ -e "$ROOT/state-homelab/builds/$c1" ]; then
      fail "$t" "partial build artifact kept"
    elif [ -e "$ROOT/state-homelab/worktrees/$c1" ]; then
      fail "$t" "worktree left behind"
    else
      run_deploy homelab
      if [ "$RC" -ne 0 ]; then
        fail "$t" "fourth run exit $RC: $(cat "$ROOT/err")"
      elif [ "$(count_go)" != "3" ]; then
        fail "$t" "fourth run built failed commit again: $(count_go)"
      elif [ "$(count_posts)" != "1" ]; then
        fail "$t" "fourth run reported again: $(count_posts)"
      elif ! grep -q 'no green commit' "$ROOT/out"; then
        fail "$t" "fourth run stdout: $(cat "$ROOT/out")"
      else
        pass "$t"
      fi
    fi
  fi
}

test_profile_failure() {
  setup_case profilefail
  local c1
  c1="$(add_commit c1 README.md)"
  clear_checks
  set_check "$c1" completed success 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  touch "$FAKE_DIR/hm-fail"
  run_deploy homelab
  local t="failed profile build leaves live things as they were"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "exit 0"
  elif ! binary_untouched homelab; then
    fail "$t" "live binary changed"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
    fail "$t" "checkout HEAD moved"
  elif [ -e "$ROOT/state-homelab/builds/$c1" ]; then
    fail "$t" "partial build artifact kept"
  elif [ -e "$ROOT/state-homelab/worktrees/$c1" ]; then
    fail "$t" "worktree left behind"
  else
    pass "$t"
  fi
}

test_lock() {
  setup_case lock
  local c1
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  touch "$FAKE_DIR/go-block"
  (deploy_with homelab "$ROOT/out1" "$ROOT/err1"; echo $? >"$ROOT/rc1") &
  local bg=$!
  local i
  for i in $(seq 1 100); do
    [ -f "$FAKE_DIR/go-started" ] && break
    sleep 0.05
  done
  local t="a second run while one is going exits without doing anything"
  if [ ! -f "$FAKE_DIR/go-started" ]; then
    fail "$t" "first run never started building"
    rm -f "$FAKE_DIR/go-block"
    wait "$bg" 2>/dev/null
    return
  fi
  deploy_with homelab "$ROOT/out2" "$ROOT/err2"
  local rc2=$?
  local go_before
  go_before="$(count_go)"
  if [ "$rc2" -ne 0 ]; then
    fail "$t" "second run exit $rc2: $(cat "$ROOT/err2")"
  elif ! grep -q 'another run is in progress' "$ROOT/out2"; then
    fail "$t" "stdout: $(cat "$ROOT/out2")"
  elif [ "$go_before" != "1" ]; then
    fail "$t" "second run called go: $(count_go)"
  elif [ "$(count_posts)" != "0" ]; then
    fail "$t" "second run reported"
  else
    rm -f "$FAKE_DIR/go-block"
    wait "$bg" 2>/dev/null
    if [ "$(cat "$ROOT/rc1")" != "0" ]; then
      fail "$t" "first run exit $(cat "$ROOT/rc1"): $(cat "$ROOT/err1")"
    elif ! grep -q "built $c1" "$ROOT/out1"; then
      fail "$t" "first run stdout: $(cat "$ROOT/out1")"
    elif [ "$(count_go)" != "1" ]; then
      fail "$t" "total go calls $(count_go)"
    else
      pass "$t"
    fi
  fi
}

order_index() { grep -n -- "$1" "$FAKE_DIR/order.log" | head -1 | cut -d: -f1; }
order_last_index() { grep -n -- "$1" "$FAKE_DIR/order.log" | tail -1 | cut -d: -f1; }
order_count() { if [ -f "$FAKE_DIR/order.log" ]; then grep -c -- "$1" "$FAKE_DIR/order.log" || true; else echo 0; fi; }
bus_notes() {
  python3 - "$1" <<'PY'
import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(",".join(r[0] for r in c.execute("SELECT x FROM notes ORDER BY rowid")))
PY
}
bus_version() {
  python3 - "$1" <<'PY'
import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(c.execute("SELECT COALESCE(MAX(version),0) FROM schema_version").fetchone()[0])
PY
}
aside_dir() { ls -1d "$1".after-deploy-* 2>/dev/null | head -1; }

test_homelab_good_deploy() {
  setup_case homelabgood
  local c1 c2 t u
  c1="$(add_commit c1 go/mission/main.go)"
  c2="$(add_commit c2 nix/services/openbao-host-shared.json)"
  clear_checks
  set_check "$c1" completed success 0
  set_check "$c2" completed success 0
  printf 'new-rex\n' >"$FAKE_DIR/nixstore/rex-bin-new"
  ln -sf "$FAKE_DIR/nixstore/rex-bin-new" "$FAKE_DIR/nixstore/new-generation/bin/rex"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="homelab good deploy installs in order, checks and reports"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$c2" ]; then
    fail "$t" "checkout not at $c2"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c2" ]; then
    fail "$t" "deployed not recorded"
  elif ! live_version homelab | grep -q "$c2"; then
    fail "$t" "live mission not version $c2: $(live_version homelab)"
  elif [ "$(order_index 'new-mission migration')" -ge "$(order_index 'systemctl --user stop')" ]; then
    fail "$t" "migration copy was not before stopping: $(cat "$FAKE_DIR/order.log")"
  elif [ "$(order_last_index 'dispatch --running')" -ge "$(order_index 'systemctl --user stop')" ]; then
    fail "$t" "turn wait was not before stopping: $(cat "$FAKE_DIR/order.log")"
  elif [ "$(order_last_index 'systemctl --user stop')" -ge "$(order_index 'hm switch')" ]; then
    fail "$t" "switch was not after stops"
  elif [ "$(order_index 'hm switch')" -ge "$(order_index 'systemctl --user start')" ]; then
    fail "$t" "starts were not after the switch"
  elif [ "$(order_last_index 'rex server status')" -le "$(order_last_index 'systemctl --user start')" ]; then
    fail "$t" "rex pid was not checked after start"
  elif [ "$(order_last_index 'mission --json doctor')" -le "$(order_last_index 'rex server status')" ]; then
    fail "$t" "doctor was not checked after rex"
  elif [ "$(order_index 'mission --json --as captain-deploy post')" -le "$(order_last_index 'mission --json doctor')" ]; then
    fail "$t" "report was not last"
  elif [ "$(order_count 'systemctl --user stop')" != "5" ] || [ "$(order_count 'systemctl --user start')" != "5" ]; then
    fail "$t" "expected 5 stops and 5 starts"
  elif [ "$(grep -c 'activate ' "$FAKE_DIR/order.log")" != "0" ]; then
    fail "$t" "rollback ran on a good deploy"
  elif [ "$(aside_dir "$ROOT/home-homelab/.local/state/mission/bus.db")" != "" ]; then
    fail "$t" "bus was moved aside"
  elif [ ! -f "$ROOT/state-homelab/backups/1/mission" ] || [ ! -f "$ROOT/state-homelab/backups/1/bus/bus.db" ]; then
    fail "$t" "backup set missing"
  elif ! has_post_label "result=ok"; then
    fail "$t" "post lacks result=ok: $(last_post)"
  elif ! has_post_label "machine=homelab"; then
    fail "$t" "post lacks machine label"
  elif ! has_post_label "commit=$c2"; then
    fail "$t" "post lacks commit label"
  elif [ "$(post_text_has 'open holotable windows need reopening')" != yes ]; then
    fail "$t" "post lacks reopen line: $(last_post)"
  elif [ "$(post_text_has 'c1')" != yes ] || [ "$(post_text_has 'c2')" != yes ]; then
    fail "$t" "post lacks merge titles: $(last_post)"
  elif [ "$(post_text_has 'took ')" != yes ]; then
    fail "$t" "post lacks duration"
  elif [ "$(post_text_has 'the Mac needs')" != yes ]; then
    fail "$t" "post lacks Mac line"
  elif [ "$(post_text_has 'rex waits for a restart')" != yes ]; then
    fail "$t" "post lacks rex wait line"
  elif [ "$(post_text_has 'openbao-hosts converge')" != yes ]; then
    fail "$t" "post lacks grants line"
  elif [ "$(grep '^systemctl --user stop ' "$FAKE_DIR/order.log" | sed 's/.*stop //' | paste -sd' ' -)" != "mission-dispatch-commander.service mission-slack.service mission-serve.service mission-backup.service mission-backup-files.timer" ]; then
    fail "$t" "stop order wrong: $(grep '^systemctl --user stop ' "$FAKE_DIR/order.log")"
  elif [ "$(grep '^systemctl --user start ' "$FAKE_DIR/order.log" | sed 's/.*start //' | paste -sd' ' -)" != "mission-dispatch-commander.service mission-slack.service mission-serve.service mission-backup.service mission-backup-files.timer" ]; then
    fail "$t" "start order wrong: $(grep '^systemctl --user start ' "$FAKE_DIR/order.log")"
  else
    for u in mission-dispatch-commander.service mission-slack.service mission-serve.service mission-backup.service mission-backup-files.timer; do
      [ "$(cat "$FAKE_DIR/units/$u")" = active ] || { fail "$t" "$u is not active"; return; }
    done
    pass "$t"
  fi
}

test_devbox_good_deploy() {
  setup_case devboxgood
  local c1 t
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  add_report 1 ok "$c1" homelab
  mkdir -p "$ROOT/state-devbox"
  printf '%s\n' "$BASE" >"$ROOT/state-devbox/deployed"
  run_deploy devbox
  t="devbox good deploy installs only the dispatcher in order"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$(cat "$ROOT/state-devbox/deployed")" != "$c1" ]; then
    fail "$t" "deployed not recorded"
  elif ! live_version devbox | grep -q "$c1"; then
    fail "$t" "live mission not version $c1"
  elif [ "$(order_count 'new-mission migration')" != "0" ]; then
    fail "$t" "devbox touched a bus copy"
  elif [ "$(order_count 'bao status')" != "0" ]; then
    fail "$t" "devbox checked OpenBao"
  elif [ "$(order_count 'systemctl --user stop')" != "1" ] || [ "$(order_count 'systemctl --user start')" != "1" ]; then
    fail "$t" "expected one stop and one start: $(cat "$FAKE_DIR/systemctl.log")"
  elif [ "$(order_last_index 'dispatch --running')" -ge "$(order_index 'systemctl --user stop')" ]; then
    fail "$t" "turn wait was not before stopping"
  elif [ "$(order_last_index 'systemctl --user stop')" -ge "$(order_index 'hm switch')" ]; then
    fail "$t" "switch was not after stop"
  elif [ "$(order_index 'hm switch')" -ge "$(order_index 'systemctl --user start')" ]; then
    fail "$t" "start was not after switch"
  elif [ "$(order_last_index 'rex server status')" -le "$(order_last_index 'systemctl --user start')" ]; then
    fail "$t" "rex pid not checked after start"
  elif [ "$(order_last_index 'mission --json doctor')" -le "$(order_last_index 'rex server status')" ]; then
    fail "$t" "doctor not checked after rex"
  elif [ "$(order_index 'mission --json --as captain-deploy post')" -le "$(order_last_index 'mission --json doctor')" ]; then
    fail "$t" "report not last"
  elif ! has_post_label "machine=devbox" || ! has_post_label "result=ok" || ! has_post_label "commit=$c1"; then
    fail "$t" "post labels wrong: $(last_post)"
  elif [ "$(post_text_has 'rex waits for a restart')" != no ]; then
    fail "$t" "devbox claimed rex changed"
  elif [ "$(post_text_has 'the Mac needs')" != yes ]; then
    fail "$t" "post lacks Mac line"
  elif [ "$(cat "$FAKE_DIR/units/mission-dispatch-commander.service")" != active ]; then
    fail "$t" "dispatcher not active"
  elif [ -e "$FAKE_DIR/sudo.log" ]; then
    fail "$t" "sudo was used"
  elif [ "$(svc_units_allowed 'mission-dispatch-commander.service')" != "" ]; then
    fail "$t" "unit outside devbox list: $(svc_units_allowed 'mission-dispatch-commander.service')"
  elif grep -q 'rex.service' "$FAKE_DIR/systemctl.log" "$FAKE_DIR/order.log" 2>/dev/null; then
    fail "$t" "rex.service was named"
  else
    pass "$t"
  fi
}

test_start_only_what_was_running() {
  setup_case partialunits
  local c1 t
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  printf 'inactive
' >"$FAKE_DIR/units/mission-backup-files.timer"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="only the services that were running before are started again"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif grep -q 'start mission-backup-files.timer' "$FAKE_DIR/order.log"; then
    fail "$t" "inactive unit was started: $(grep 'start ' "$FAKE_DIR/order.log")"
  elif [ "$(cat "$FAKE_DIR/units/mission-backup-files.timer")" != inactive ]; then
    fail "$t" "inactive unit is now $(cat "$FAKE_DIR/units/mission-backup-files.timer")"
  elif [ "$(order_count 'systemctl --user start')" != "4" ]; then
    fail "$t" "expected 4 starts, got $(order_count 'systemctl --user start')"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c1" ]; then
    fail "$t" "deploy did not finish"
  else
    pass "$t"
  fi
}

test_npm_ci_on_lock_change() {
  setup_case npmskip
  local c1 t
  c1="$(add_commit c1 pi/.pi/agent/extensions/web-fetch/package-lock.json)"
  clear_checks
  set_check "$c1" completed success 0
  printf '%s\n' "$FAKE_DIR/nixstore/old-generation" >"$FAKE_DIR/build-result"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="web-fetch lock change runs npm ci without restarts"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif ! grep -q 'no restarts needed' "$ROOT/out"; then
    fail "$t" "stdout: $(cat "$ROOT/out")"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$c1" ]; then
    fail "$t" "checkout did not fast-forward"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c1" ]; then
    fail "$t" "deployed not recorded"
  elif ! grep -q 'npm.*web-fetch.* ci' "$FAKE_DIR/npm.log" 2>/dev/null; then
    fail "$t" "npm ci did not run: $(cat "$FAKE_DIR/npm.log" 2>/dev/null)"
  elif [ -e "$FAKE_DIR/systemctl.log" ]; then
    fail "$t" "systemctl was called: $(cat "$FAKE_DIR/systemctl.log")"
  elif ! binary_untouched homelab; then
    fail "$t" "live binary was replaced without a mission change"
  elif ! has_post_label "result=ok"; then
    fail "$t" "post lacks result=ok"
  else
    pass "$t"
  fi
}

test_service_failure_rolls_back() {
  setup_case svcfail
  local c1 c2 t
  c1="$(add_commit c1 go/mission/main.go)"
  c2="$(add_commit c2 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  set_check "$c2" in_progress "" 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  printf 'mission-slack.service\n' >"$FAKE_DIR/start-fail"
  printf '1\n' >"$FAKE_DIR/start-fail-count"
  run_deploy homelab
  t="a failing service goes back and reports failure"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "exit 0"
  elif ! live_version homelab | grep -q "$BASE"; then
    fail "$t" "old binary was not restored: $(live_version homelab)"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
    fail "$t" "checkout was not restored"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$BASE" ]; then
    fail "$t" "deployed moved"
  elif ! grep -qxF "$c1" "$ROOT/state-homelab/failed"; then
    fail "$t" "failed commit not recorded"
  elif [ "$(cat "$FAKE_DIR/current-generation")" != "$FAKE_DIR/nixstore/old-generation" ]; then
    fail "$t" "earlier generation was not activated"
  elif [ "$(grep -c 'activate ' "$FAKE_DIR/order.log")" = "0" ]; then
    fail "$t" "activate was not run"
  elif [ "$(cat "$FAKE_DIR/units/mission-slack.service")" != active ]; then
    fail "$t" "service is not active after rollback"
  elif ! has_post_label "mission.reason=failure" || ! has_post_label "result=failed" || ! has_post_label "commit=$c1"; then
    fail "$t" "failure labels missing: $(last_post)"
  elif [ "$(post_text_has 'what failed')" != yes ] || [ "$(post_text_has 'service mission-slack.service')" != yes ] || [ "$(post_text_has 'what runs now')" != yes ]; then
    fail "$t" "failure text missing: $(last_post)"
  else
    pass "$t"
  fi
  set_check "$c2" completed success 0
  run_deploy homelab
  t="the commit after a failed one is tried while the failed one is not"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c2" ]; then
    fail "$t" "next green commit was not deployed"
  elif [ "$(grep -c "buildRevision=$c1" "$FAKE_DIR/go.log")" != "1" ]; then
    fail "$t" "failed commit was built again"
  elif [ "$(grep -c "buildRevision=$c2" "$FAKE_DIR/go.log")" != "1" ]; then
    fail "$t" "next green commit was not built"
  else
    pass "$t"
  fi
}

test_doctor_failure_rolls_back() {
  setup_case docfail
  local c1 t
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  printf '2\n' >"$FAKE_DIR/doctor-fail-at"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="a failing doctor check goes back"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "exit 0"
  elif ! live_version homelab | grep -q "$BASE"; then
    fail "$t" "old binary not restored"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
    fail "$t" "checkout not restored"
  elif ! grep -qxF "$c1" "$ROOT/state-homelab/failed"; then
    fail "$t" "failed commit not recorded"
  elif ! has_post_label "mission.reason=failure"; then
    fail "$t" "failure reason missing"
  elif [ "$(post_text_has 'doctor check failed: post')" != yes ]; then
    fail "$t" "text does not name doctor: $(last_post)"
  elif [ "$(cat "$FAKE_DIR/doctor-count")" -lt 3 ]; then
    fail "$t" "checks were not rerun after rollback"
  else
    pass "$t"
  fi
}

test_slow_service_does_not_roll_back() {
  setup_case slowservice
  local c1 t
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  printf '2\n' >"$FAKE_DIR/doctor-fail-at"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  TEST_HEALTH_WAIT=5 run_deploy homelab
  t="a service that needs a moment after its restart does not roll back"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/out")"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c1" ]; then
    fail "$t" "deployed is not $c1"
  elif grep -q 'rolling back' "$ROOT/out"; then
    fail "$t" "rolled back"
  else
    pass "$t"
  fi

  setup_case brokenservice
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  printf '2\n' >"$FAKE_DIR/doctor-fail-from"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  TEST_HEALTH_WAIT=1 run_deploy homelab
  t="a service that stays broken still rolls back when the wait is over"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "deploy succeeded"
  elif [ "$(cat "$FAKE_DIR/doctor-count")" -lt 4 ]; then
    fail "$t" "did not repeat the check"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$BASE" ]; then
    fail "$t" "deployed moved"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
    fail "$t" "checkout not restored"
  elif ! grep -q 'doctor check failed: post' "$ROOT/out"; then
    fail "$t" "no reason: $(cat "$ROOT/out")"
  else
    pass "$t"
  fi
}

test_wrong_version_rolls_back() {
  setup_case wrongver
  local c1 t
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  touch "$FAKE_DIR/wrong-version"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="a wrong version goes back"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "exit 0"
  elif ! live_version homelab | grep -q "$BASE"; then
    fail "$t" "old binary not restored"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
    fail "$t" "checkout not restored"
  elif ! grep -qxF "$c1" "$ROOT/state-homelab/failed"; then
    fail "$t" "failed commit not recorded"
  elif [ "$(post_text_has 'mission version is not')" != yes ]; then
    fail "$t" "text does not name version: $(last_post)"
  else
    pass "$t"
  fi
}

test_switch_failure_rolls_back() {
  setup_case switchfail
  local c1 t
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  touch "$FAKE_DIR/hm-switch-fail"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="a failing switch goes back"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "exit 0"
  elif ! live_version homelab | grep -q "$BASE"; then
    fail "$t" "old binary not restored"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
    fail "$t" "checkout not restored"
  elif [ "$(cat "$FAKE_DIR/current-generation")" != "$FAKE_DIR/nixstore/old-generation" ]; then
    fail "$t" "earlier generation not activated"
  elif ! grep -qxF "$c1" "$ROOT/state-homelab/failed"; then
    fail "$t" "failed commit not recorded"
  elif [ "$(post_text_has 'switch failed')" != yes ]; then
    fail "$t" "text does not name switch: $(last_post)"
  else
    pass "$t"
  fi
}

test_migration_copy_failure_stops_early() {
  setup_case migcopyfail
  local c1 t bus rc
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  touch "$FAKE_DIR/migrate-fail"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  bus="$ROOT/home-homelab/.local/state/mission/bus.db"
  run_deploy homelab
  t="a migration failing on the copy stops before any service stops"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "exit 0"
  elif grep -q 'systemctl --user stop' "$FAKE_DIR/systemctl.log" 2>/dev/null; then
    fail "$t" "a service was stopped: $(cat "$FAKE_DIR/systemctl.log")"
  elif grep -q 'systemctl --user start' "$FAKE_DIR/systemctl.log" 2>/dev/null; then
    fail "$t" "a service was started"
  elif [ -e "$FAKE_DIR/hm.log" ] && grep -q '^switch ' "$FAKE_DIR/hm.log"; then
    fail "$t" "switch ran"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
    fail "$t" "checkout moved"
  elif ! binary_untouched homelab; then
    fail "$t" "live binary changed"
  elif [ "$(bus_version "$bus")" != "1" ] || [ "$(bus_notes "$bus")" != "before" ]; then
    fail "$t" "live bus changed: version $(bus_version "$bus") notes $(bus_notes "$bus")"
  elif [ -d "$ROOT/state-homelab/backups" ]; then
    fail "$t" "backup set was created before stopping"
  elif ! grep -qxF "$c1" "$ROOT/state-homelab/failed"; then
    fail "$t" "failed commit not recorded"
  elif ! has_post_label "mission.reason=failure" || [ "$(post_text_has 'copy of the bus')" != yes ]; then
    fail "$t" "failure report wrong: $(last_post)"
  else
    pass "$t"
  fi
}

test_bus_migration_rolls_back() {
  setup_case migroll
  local c1 t bus rc aside
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  printf '2\n' >"$FAKE_DIR/migrate-to"
  touch "$FAKE_DIR/bus-bump"
  printf '2\n' >"$FAKE_DIR/doctor-fail-at"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  bus="$ROOT/home-homelab/.local/state/mission/bus.db"
  run_deploy homelab
  MISSION_BUS="$bus" "$ROOT/home-homelab/.local/bin/mission" --json channels >/dev/null 2>&1
  rc=$?
  t="a migrated bus goes back to one the old binary opens"
  aside="$(aside_dir "$bus")"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "exit 0"
  elif [ "$rc" -ne 0 ]; then
    fail "$t" "old binary cannot open restored bus"
  elif [ "$(bus_version "$bus")" != "1" ]; then
    fail "$t" "live bus schema is $(bus_version "$bus"), want 1"
  elif [ "$(bus_notes "$bus")" != "before" ]; then
    fail "$t" "live bus notes: $(bus_notes "$bus")"
  elif [ -z "$aside" ]; then
    fail "$t" "replaced bus not kept beside the bus"
  elif [ "$(bus_version "$aside/bus.db")" != "2" ]; then
    fail "$t" "kept bus schema is $(bus_version "$aside/bus.db"), want 2"
  elif [ "$(bus_notes "$aside/bus.db")" != "before,migrated,during" ]; then
    fail "$t" "kept bus notes: $(bus_notes "$aside/bus.db")"
  elif ! has_post_label "mission.reason=failure"; then
    fail "$t" "failure report missing reason"
  else
    pass "$t"
  fi
}

test_bus_without_migration_not_replaced() {
  setup_case nomig
  local c1 t bus
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  touch "$FAKE_DIR/bus-bump"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  bus="$ROOT/home-homelab/.local/state/mission/bus.db"
  run_deploy homelab
  t="a deploy without a migration never replaces the bus"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$(bus_version "$bus")" != "1" ]; then
    fail "$t" "bus schema changed"
  elif [ "$(bus_notes "$bus")" != "before,during" ]; then
    fail "$t" "bus was replaced: $(bus_notes "$bus")"
  elif [ "$(aside_dir "$bus")" != "" ]; then
    fail "$t" "bus was moved aside"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c1" ]; then
    fail "$t" "deploy did not finish"
  elif [ "$(bus_notes "$ROOT/state-homelab/backups/1/bus/bus.db")" != "before" ]; then
    fail "$t" "backup snapshot was not the pre-deploy bus"
  else
    pass "$t"
  fi
}

test_tracker_failure_does_not_roll_back() {
  setup_case trackerok
  local c1 t
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  printf '2\n' >"$FAKE_DIR/tracker-fail-at"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="a tracker check failing in doctor does not undo the deploy"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c1" ]; then
    fail "$t" "deploy was not kept"
  elif ! live_version homelab | grep -q "$c1"; then
    fail "$t" "new binary not active"
  elif grep -q 'activate ' "$FAKE_DIR/order.log"; then
    fail "$t" "rollback ran"
  elif [ -e "$ROOT/state-homelab/failed" ]; then
    fail "$t" "commit was marked failed"
  elif ! has_post_label "result=ok"; then
    fail "$t" "success report missing"
  else
    pass "$t"
  fi
}

test_running_turns_delay_and_limit() {
  setup_case turndelay
  local c1 t
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  printf '1\n' >"$FAKE_DIR/turns"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="a running turn delays the restart"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$(order_count 'dispatch --running')" -lt 2 ]; then
    fail "$t" "did not wait for the second check"
  elif [ "$(order_last_index 'dispatch --running')" -ge "$(order_index 'systemctl --user stop')" ]; then
    fail "$t" "stopped while a turn was running"
  elif ! grep -q 'waiting for 1 running turn' "$ROOT/out"; then
    fail "$t" "no wait message"
  else
    pass "$t"
  fi

  setup_case turnlimit
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  printf '1000\n' >"$FAKE_DIR/turns"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  local started ended
  started="$(date +%s)"
  TEST_TURN_WAIT=1 run_deploy homelab
  ended="$(date +%s)"
  t="a running turn does not delay the restart beyond the limit"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ "$((ended - started))" -lt 1 ]; then
    fail "$t" "did not wait up to the limit"
  elif [ "$((ended - started))" -gt 6 ]; then
    fail "$t" "waited too long: $((ended - started))s"
  elif ! grep -q 'running turns still present' "$ROOT/out"; then
    fail "$t" "no limit message: $(cat "$ROOT/out")"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c1" ]; then
    fail "$t" "deploy did not continue"
  else
    pass "$t"
  fi

  setup_case turnunsupported
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  touch "$FAKE_DIR/turns-unsupported"
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  TEST_TURN_WAIT=3 run_deploy homelab
  t="a mission that cannot list running turns does not delay the restart"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif grep -q 'waiting for\|running turns still present' "$ROOT/out"; then
    fail "$t" "waited: $(cat "$ROOT/out")"
  else
    pass "$t"
  fi
}

test_backups_keep_five() {
  setup_case backupfive
  local i c t
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  for i in 1 2 3 4 5 6; do
    c="$(add_commit "c$i" go/mission/main.go)"
    clear_checks
    set_check "$c" completed success 0
    run_deploy homelab
    if [ "$RC" -ne 0 ]; then
      fail "backups keep last five sets" "run $i exit $RC: $(cat "$ROOT/err")"
      return
    fi
  done
  t="the last five backup sets are kept"
  local count
  count="$(ls -1d "$ROOT/state-homelab/backups"/* 2>/dev/null | wc -l | tr -d ' ')"
  if [ "$count" != "5" ]; then
    fail "$t" "backup sets: $count"
  elif [ -e "$ROOT/state-homelab/backups/1" ]; then
    fail "$t" "oldest backup set was kept"
  elif [ ! -f "$ROOT/state-homelab/backups/6/mission" ] || [ ! -f "$ROOT/state-homelab/backups/6/bus/bus.db" ]; then
    fail "$t" "newest backup set incomplete"
  else
    pass "$t"
  fi
}

test_units_override() {
  setup_case unitsoverride
  local c1 t bad
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  for u in proof-a.service proof-b.service; do
    printf 'active\n' >"$FAKE_DIR/units/$u"
  done
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  TEST_DEPLOY_UNITS="proof-a.service proof-b.service" run_deploy homelab
  t="DEPLOY_UNITS names the units to check and restart"
  bad="$(svc_units_allowed "proof-a.service proof-b.service")"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ -n "$bad" ]; then
    fail "$t" "unit outside the list: $bad"
  elif ! grep -q 'stop proof-a.service' "$FAKE_DIR/systemctl.log"; then
    fail "$t" "proof-a.service was not stopped"
  elif grep -q 'mission-serve.service' "$FAKE_DIR/systemctl.log"; then
    fail "$t" "a default unit was touched"
  elif [ "$(cat "$ROOT/state-homelab/deployed")" != "$c1" ]; then
    fail "$t" "deploy did not finish"
  else
    pass "$t"
  fi
}

test_rollback_after_prune() {
  setup_case prunerollback
  local i c keep c6 t
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  for i in 1 2 3 4 5; do
    c="$(add_commit "c$i" go/mission/main.go)"
    clear_checks
    set_check "$c" completed success 0
    run_deploy homelab
    if [ "$RC" -ne 0 ]; then
      fail "backup set keeps its mission for rollback" "run $i exit $RC: $(cat "$ROOT/err")"
      return
    fi
    keep="$c"
  done
  c6="$(add_commit c6 go/mission/main.go)"
  clear_checks
  set_check "$c6" completed success 0
  rm -f "$FAKE_DIR/doctor-count"
  printf '2\n' >"$FAKE_DIR/doctor-fail-at"
  run_deploy homelab
  t="a rollback after pruning backup sets still restores the old binary"
  if [ "$RC" -eq 0 ]; then
    fail "$t" "exit 0"
  elif ! live_version homelab | grep -q "$keep"; then
    fail "$t" "old binary not restored: $(live_version homelab)"
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$keep" ]; then
    fail "$t" "checkout not restored"
  elif [ "$(ls -1d "$ROOT/state-homelab/backups"/* 2>/dev/null | wc -l | tr -d ' ')" != "5" ]; then
    fail "$t" "backup set count is not five"
  elif [ ! -f "$ROOT/state-homelab/backups/6/mission" ]; then
    fail "$t" "the new backup set was pruned"
  elif [ "$(post_text_has 'what runs now: ')" != yes ] || [ "$(post_text_has 'checks failed')" = yes ]; then
    fail "$t" "rollback checks did not pass: $(last_post)"
  else
    pass "$t"
  fi
}

test_commands_stay_within_the_list() {
  setup_case safecommands
  local c1 t bad
  c1="$(add_commit c1 go/mission/main.go)"
  clear_checks
  set_check "$c1" completed success 0
  mkdir -p "$ROOT/state-homelab"
  printf '%s\n' "$BASE" >"$ROOT/state-homelab/deployed"
  run_deploy homelab
  t="no command touches rex.service, uses sudo or names a unit outside the list"
  bad="$(svc_units_allowed "mission-dispatch-commander.service mission-slack.service mission-serve.service mission-backup.service mission-backup-files.timer")"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$ROOT/err")"
  elif [ -e "$FAKE_DIR/sudo.log" ]; then
    fail "$t" "sudo was used: $(cat "$FAKE_DIR/sudo.log")"
  elif [ -n "$bad" ]; then
    fail "$t" "unit outside the list or action: $bad"
  elif grep -q 'rex.service' "$FAKE_DIR/systemctl.log" 2>/dev/null; then
    fail "$t" "rex.service was touched"
  elif grep -q 'rex.service' "$FAKE_DIR/order.log" 2>/dev/null; then
    fail "$t" "rex.service was named by a command"
  else
    pass "$t"
  fi
}

test_green_build
test_check_only
test_pending_red
test_multiple_green
test_pr_not_picked
test_devbox_wait_build
test_devbox_refuse
test_refusals
test_failed_build
test_profile_failure
test_lock
test_homelab_good_deploy
test_devbox_good_deploy
test_start_only_what_was_running
test_npm_ci_on_lock_change
test_service_failure_rolls_back
test_doctor_failure_rolls_back
test_slow_service_does_not_roll_back
test_wrong_version_rolls_back
test_switch_failure_rolls_back
test_migration_copy_failure_stops_early
test_bus_migration_rolls_back
test_bus_without_migration_not_replaced
test_tracker_failure_does_not_roll_back
test_running_turns_delay_and_limit
test_backups_keep_five
test_commands_stay_within_the_list
test_rollback_after_prune
test_units_override

echo "---"
echo "$PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
