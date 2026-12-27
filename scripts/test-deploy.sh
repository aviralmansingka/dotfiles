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
if [ -f "$FAKE_DIR/go-block" ]; then
  touch "$FAKE_DIR/go-started"
  while [ -f "$FAKE_DIR/go-block" ]; do sleep 0.05; done
fi
if [ -f "$FAKE_DIR/go-fail" ]; then exit 1; fi
out=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-o" ]; then out="$arg"; fi
  prev="$arg"
done
[ -n "$out" ] || exit 2
printf 'fake mission binary %s\n' "$*" >"$out"
STUB
chmod +x "$BIN/go"

cat >"$BIN/home-manager" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
case "${1:-}" in
build)
  printf 'build %s\n' "$*" >>"$FAKE_DIR/hm.log"
  if [ -f "$FAKE_DIR/hm-fail" ]; then exit 1; fi
  result="${FAKE_HD_RESULT:-$FAKE_DIR/nixstore/new-generation}"
  mkdir -p "$(dirname "$result")"
  rm -f result
  ln -s "$result" result
  ;;
generations)
  printf '2026-12-27 10:00 : id 42 -> %s\n' "${FAKE_HD_RUNNING:-$FAKE_DIR/nixstore/old-generation}"
  ;;
switch)
  printf 'switch %s\n' "$*" >>"$FAKE_DIR/hm.log"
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
import json, os, sys
args = sys.argv[1:]
with open(os.path.join(os.environ["FAKE_DIR"], "mission.log"), "a") as log:
    log.write(json.dumps(args) + "\n")
if "read" in args:
    path = os.path.join(os.environ["FAKE_DIR"], "reports.json")
    messages = []
    if os.path.exists(path):
        with open(path) as f:
            messages = json.load(f)
    print(json.dumps({"ok": True, "data": {"messages": messages}}))
else:
    print(json.dumps({"ok": True, "data": {}}))
STUB
chmod +x "$BIN/mission"

setup_case() {
  ROOT="$TMP/$1"
  FAKE_DIR="$ROOT/fake"
  mkdir -p "$FAKE_DIR/nixstore/old-generation" "$FAKE_DIR/nixstore/new-generation"
  for role in homelab devbox; do
    mkdir -p "$ROOT/home-$role/.config/fleet" "$ROOT/home-$role/.config/git" "$ROOT/home-$role/.local/bin"
    printf '%s\n' "$role" >"$ROOT/home-$role/.config/fleet/profile"
    printf 'live-binary\n' >"$ROOT/home-$role/.local/bin/mission"
    printf '[include]\n\tpath = ssh-rewrite\n' >"$ROOT/home-$role/.config/git/config"
    printf '[url "%s/no-such-ssh-remote/"]\n\tinsteadOf = %s/remote.git\n' "$ROOT" "$ROOT" >"$ROOT/home-$role/.config/git/ssh-rewrite"
  done
  git init -q --bare "$ROOT/remote.git"
  git init -q -b main "$ROOT/seed"
  git -C "$ROOT/seed" config user.email test@example.com
  git -C "$ROOT/seed" config user.name Test
  mkdir -p "$ROOT/seed/scripts" "$ROOT/seed/go/mission"
  cp "$REPO/scripts/switch" "$ROOT/seed/scripts/switch"
  chmod +x "$ROOT/seed/scripts/switch"
  printf 'package main\nfunc main() {}\n' >"$ROOT/seed/go/mission/main.go"
  printf 'base\n' >"$ROOT/seed/README.md"
  git -C "$ROOT/seed" add -A
  git -C "$ROOT/seed" commit -qm base
  BASE="$(git -C "$ROOT/seed" rev-parse HEAD)"
  git -C "$ROOT/seed" remote add origin "$ROOT/remote.git"
  git -C "$ROOT/seed" push -q origin main
  git clone -q -b main "$ROOT/remote.git" "$ROOT/checkout"
  git -C "$ROOT/checkout" config user.email test@example.com
  git -C "$ROOT/checkout" config user.name Test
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
  env HOME="$ROOT/home-$role" DEPLOY_ROLE="$role" DEPLOY_REPO="$ROOT/checkout" \
    DEPLOY_REMOTE=origin DEPLOY_BRANCH=main DEPLOY_STATE_DIR="$ROOT/state-$role" \
    DEPLOY_BUS_CHANNEL=deploys DEPLOY_GH=gh DEPLOY_GO=go DEPLOY_MISSION=mission \
    DEPLOY_HOME_MANAGER=home-manager PATH="$BIN:$REAL_PATH" FAKE_DIR="$FAKE_DIR" \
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
  elif [ "$(git -C "$ROOT/checkout" rev-parse HEAD)" != "$BASE" ]; then
    fail "$t" "checkout moved"
  elif [ "$(cat "$ROOT/home-homelab/.local/bin/mission")" != "live-binary" ]; then
    fail "$t" "live mission binary changed"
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
  elif [ "$(cat "$ROOT/home-homelab/.local/bin/mission")" != "live-binary" ]; then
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
  elif grep -q "$c1" "$ROOT/out"; then
    fail "$t" "built older commit too: $(cat "$ROOT/out")"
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
    elif [ "$(cat "$ROOT/home-homelab/.local/bin/mission")" != "live-binary" ]; then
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
  elif [ "$(cat "$ROOT/home-homelab/.local/bin/mission")" != "live-binary" ]; then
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

echo "---"
echo "$PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
