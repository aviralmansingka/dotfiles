#!/usr/bin/env bash
# Offline test for scripts/bootstrap.sh (first bring-up: Nix, profile, switch).
# Paths: scripts/bootstrap.sh scripts/test-bootstrap.sh install.sh
#
# Stub `nix`, `curl`, `sudo` and a stub Nix installer stand in for the real
# ones; HOME, the Nix default profile and nix.conf are temporary paths, and PATH
# holds only the stubs plus a few coreutils, so a real Nix on the machine is
# never found or run. Nothing is downloaded, built or activated.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BOOT="${BOOTSTRAP_SH:-$REPO/scripts/bootstrap.sh}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

PASS=0
FAIL=0
pass() { echo "PASS $1"; PASS=$((PASS + 1)); }
fail() { echo "FAIL $1: ${2:-}"; FAIL=$((FAIL + 1)); }

# A PATH with only what bootstrap.sh needs from the system: no real nix.
SYS="$TMP/sys"
mkdir -p "$SYS"
for tool in sh cat cp mkdir dirname mktemp rm grep sed id uname tee env pwd printf test sha256sum; do
  src="$(PATH=/usr/bin:/bin command -v "$tool" || true)"
  [ -n "$src" ] && [ "${src#/}" != "$src" ] && ln -sf "$src" "$SYS/$tool"
done

STUB="$TMP/stub"      # on PATH from the start
NIXSTUB="$TMP/nixsrc" # the nix stub the fake installer "installs"
mkdir -p "$STUB" "$NIXSTUB"
LOG="$TMP/log"
export LOG

# nix: records argv; `eval --expr 1` works only once nix.conf has the feature
# line (or STUB_EVAL_OK=1), like a fresh upstream install.
cat >"$NIXSTUB/nix" <<'STUB'
#!/bin/sh
printf 'nix %s\n' "$*" >>"$LOG"
case "$1" in
--version) echo "nix (Nix) 2.99.0-stub" ;;
eval)
  if [ "${STUB_EVAL_OK:-0}" = 1 ] || grep -q '^experimental-features' "$FLEET_NIX_CONF" 2>/dev/null; then
    echo 1
  else
    echo "error: experimental Nix feature 'nix-command' is disabled" >&2; exit 1
  fi ;;
--extra-experimental-features) exit 0 ;;
*) echo "stub nix: unexpected $*" >&2; exit 2 ;;
esac
STUB
chmod +x "$NIXSTUB/nix"

# The fake installer: "installs" the nix stub and, like the upstream one,
# rewrites nix.conf with only build-users-group.
INSTALLER="$TMP/installer.sh"
cat >"$INSTALLER" <<INSTALLER
printf 'installer %s\n' "\$*" >>"\$LOG"
mkdir -p "\$FLEET_NIX_DEFAULT_PROFILE/bin"
cp "$NIXSTUB/nix" "\$FLEET_NIX_DEFAULT_PROFILE/bin/nix"
printf 'build-users-group = nixbld\n' >"\$FLEET_NIX_CONF"
INSTALLER
INSTALLER_SHA="$(sha256sum <"$INSTALLER")"
INSTALLER_SHA="${INSTALLER_SHA%% *}"
WRONG_SHA="0000000000000000000000000000000000000000000000000000000000000000"

# curl: records argv; a *.sha256 URL gets STUB_PUBLISHED_SHA (default: the fake
# installer's real digest), anything else gets the fake installer.
cat >"$STUB/curl" <<STUB
#!/bin/sh
printf 'curl %s\n' "\$*" >>"\$LOG"
out=""; url=""
while [ \$# -gt 0 ]; do
  case "\$1" in
  -o) out="\$2"; shift ;;
  -*) ;;
  *) url="\$1" ;;
  esac
  shift
done
case "\$url" in
*.sha256) printf '%s' "\${STUB_PUBLISHED_SHA-$INSTALLER_SHA}" >"\$out" ;;
*) cp "$INSTALLER" "\$out" ;;
esac
STUB
chmod +x "$STUB/curl"

cat >"$STUB/sudo" <<'STUB'
#!/bin/sh
printf 'sudo %s\n' "$*" >>"$LOG"
exec "$@"
STUB
chmod +x "$STUB/sudo"

# run <home> <nixprofile> <conf> [args...]; RC, $TMP/out, $TMP/err, $LOG.
run() {
  local home="$1" nixp="$2" conf="$3"
  shift 3
  : >"$LOG"
  env -i HOME="$home" USER=tester LOG="$LOG" PATH="$STUB:$SYS" \
    FLEET_NIX_DEFAULT_PROFILE="$nixp" FLEET_NIX_CONF="$conf" \
    ${STUB_EVAL_OK:+STUB_EVAL_OK="$STUB_EVAL_OK"} \
    ${BOOTSTRAP_SKIP_SWITCH:+BOOTSTRAP_SKIP_SWITCH="$BOOTSTRAP_SKIP_SWITCH"} \
    FLEET_NIX_INSTALLER_SHA256="${PIN_SHA-$INSTALLER_SHA}" \
    ${STUB_PUBLISHED_SHA+STUB_PUBLISHED_SHA="$STUB_PUBLISHED_SHA"} \
    "$SYS/sh" "$BOOT" "$@" >"$TMP/out" 2>"$TMP/err"
  RC=$?
}

switch_line() { # <ref> <profile>
  printf 'nix --extra-experimental-features nix-command flakes run %s#home-manager -- switch --flake %s#%s' "$1" "$1" "$2"
}

# (1) Usage: no profile -> exit 2, nothing called.
H="$TMP/h-usage"; mkdir -p "$H"
run "$H" "$TMP/np-usage" "$TMP/conf-usage"
if [ "$RC" -eq 2 ] && [ ! -s "$LOG" ] && grep -q 'usage:' "$TMP/err"; then
  pass "usage: no PROFILE exits 2 and calls nothing"
else
  fail "usage" "exit $RC, log [$(cat "$LOG")], err $(cat "$TMP/err")"
fi

# (2) Unknown profile: non-zero, names it, lists the four, calls nothing.
H="$TMP/h-bad"; mkdir -p "$H"
run "$H" "$TMP/np-bad" "$TMP/conf-bad" remote
missing=""
for want in macbook devbox homelab fleet; do grep -qw "$want" "$TMP/err" || missing+=" $want"; done
if [ "$RC" -ne 0 ] && [ -z "$missing" ] && grep -qF "'remote'" "$TMP/err" && [ ! -s "$LOG" ] &&
  [ ! -e "$H/.config/fleet/profile" ]; then
  pass "validation: unknown profile refused before any call (exit $RC)"
else
  fail "validation" "exit $RC, missing:$missing, log [$(cat "$LOG")], err $(cat "$TMP/err")"
fi

# (3) Fresh host: installs Nix, restores the feature line, writes the profile,
# switches with the checkout as the flake.
H="$TMP/h-fresh"; NP="$TMP/np-fresh"; CONF="$TMP/conf-fresh/nix.conf"
mkdir -p "$H" "$(dirname "$CONF")"
printf 'experimental-features = nix-command flakes\n' >"$CONF" # provisioner's pre-install write
run "$H" "$NP" "$CONF" fleet
t="fresh host"
if [ "$RC" -ne 0 ]; then
  fail "$t" "exit $RC: $(cat "$TMP/err")"
else
  grep -qx 'curl -fsSL https://releases.nixos.org/nix/nix-[0-9.]*/install -o .*' "$LOG" &&
    grep -qx 'curl -fsSL https://releases.nixos.org/nix/nix-[0-9.]*/install.sha256 -o .*' "$LOG" &&
    pass "$t: fetches the versioned upstream installer and its published sha256" ||
    fail "$t: installer fetch" "$(cat "$LOG")"
  grep -qx 'installer --daemon --yes' "$LOG" &&
    pass "$t: runs it multi-user, non-interactive" || fail "$t: installer argv" "$(cat "$LOG")"
  [ "$(grep -c '^experimental-features' "$CONF")" = 1 ] &&
    pass "$t: feature line restored once after the installer rewrite" ||
    fail "$t: nix.conf restore" "$(cat "$CONF")"
  [ "$(cat "$H/.config/fleet/profile")" = fleet ] &&
    pass "$t: profile file reads fleet" || fail "$t: profile file" "$(cat "$H/.config/fleet/profile" 2>&1)"
  [ "$(tail -n1 "$LOG")" = "$(switch_line "$REPO" fleet)" ] &&
    pass "$t: exact switch argv, default FLAKE_REF is the checkout" ||
    fail "$t: switch argv" "got [$(tail -n1 "$LOG")], want [$(switch_line "$REPO" fleet)]"
fi

# (4) Second run on the same host: no installer, nix.conf and profile untouched,
# the same switch.
conf_before="$(cat "$CONF")"
prof_stamp="$(ls -li --time-style=full-iso "$H/.config/fleet/profile")"
sleep 0.01
run "$H" "$NP" "$CONF" fleet
t="second run"
if [ "$RC" -ne 0 ]; then
  fail "$t" "exit $RC: $(cat "$TMP/err")"
else
  grep -qE '^(curl|installer|sudo) ' "$LOG" &&
    fail "$t: no install" "$(cat "$LOG")" || pass "$t: no curl, installer or sudo call"
  [ "$(cat "$CONF")" = "$conf_before" ] &&
    pass "$t: nix.conf unchanged" || fail "$t: nix.conf" "$(cat "$CONF")"
  [ "$(ls -li --time-style=full-iso "$H/.config/fleet/profile")" = "$prof_stamp" ] &&
    grep -q 'profile: fleet (unchanged' "$TMP/out" &&
    pass "$t: profile file not rewritten" || fail "$t: profile rewrite" "$(cat "$TMP/out")"
  [ "$(tail -n1 "$LOG")" = "$(switch_line "$REPO" fleet)" ] &&
    pass "$t: same switch argv" || fail "$t: switch argv" "$(tail -n1 "$LOG")"
fi

# (5) Pinned FLAKE_REF and a profile change: the file is rewritten, the switch
# names the pinned ref.
REF='github:aviralmansingka/dotfiles?rev=0123456789abcdef0123456789abcdef01234567'
run "$H" "$NP" "$CONF" devbox "$REF"
t="pinned ref"
if [ "$RC" -eq 0 ] && [ "$(cat "$H/.config/fleet/profile")" = devbox ] &&
  [ "$(tail -n1 "$LOG")" = "$(switch_line "$REF" devbox)" ]; then
  pass "$t: profile rewritten to devbox, switch uses the pinned ref"
else
  fail "$t" "exit $RC, profile $(cat "$H/.config/fleet/profile"), last [$(tail -n1 "$LOG")]"
fi

# (6) Nix present and working: a nix.conf without the line is left alone.
H="$TMP/h-present"; NP="$TMP/np-present"; CONF="$TMP/conf-present"
mkdir -p "$H" "$NP/bin"
cp "$NIXSTUB/nix" "$NP/bin/nix"
printf 'build-users-group = nixbld\n' >"$CONF"
STUB_EVAL_OK=1 run "$H" "$NP" "$CONF" homelab
t="nix present"
if [ "$RC" -eq 0 ] && [ "$(cat "$CONF")" = 'build-users-group = nixbld' ] &&
  ! grep -qE '^(curl|installer) ' "$LOG"; then
  pass "$t: no install, working nix.conf untouched"
else
  fail "$t" "exit $RC, conf [$(cat "$CONF")], log [$(cat "$LOG")]"
fi

# (7) BOOTSTRAP_SKIP_SWITCH=1: profile written, no `nix run`.
H="$TMP/h-skip"; mkdir -p "$H"
BOOTSTRAP_SKIP_SWITCH=1 STUB_EVAL_OK=1 run "$H" "$NP" "$CONF" macbook
if [ "$RC" -eq 0 ] && [ "$(cat "$H/.config/fleet/profile")" = macbook ] && ! grep -q ' run ' "$LOG"; then
  pass "skip switch: profile written, home-manager not run"
else
  fail "skip switch" "exit $RC, log [$(cat "$LOG")]"
fi

# (8) Checksum refusals: a pinned digest the download does not match, a
# published sha256 that disagrees with the pin, and an empty published file
# each stop the run before the installer executes: no installer call, no Nix,
# no profile file, no switch.
checksum_case() { # <label> <stderr pattern>
  local label="$1" want="$2"
  H="$TMP/h-sum-$label"; NP="$TMP/np-sum-$label"; CONF="$TMP/conf-sum-$label"
  mkdir -p "$H"
  run "$H" "$NP" "$CONF" fleet
  if [ "$RC" -ne 0 ] && ! grep -q '^installer ' "$LOG" && [ ! -e "$NP/bin/nix" ] &&
    [ ! -e "$H/.config/fleet/profile" ] && ! grep -q ' run ' "$LOG" && grep -q "$want" "$TMP/err"; then
    pass "checksum $label: aborts before the installer runs (exit $RC)"
  else
    fail "checksum $label" "exit $RC, log [$(cat "$LOG")], err $(cat "$TMP/err")"
  fi
}
PIN_SHA="$WRONG_SHA" checksum_case mismatch 'checksum mismatch'
STUB_PUBLISHED_SHA="$WRONG_SHA" checksum_case published 'published Nix installer sha256'
STUB_PUBLISHED_SHA="" checksum_case empty 'sha256 is empty'

# (10)-(14) `bootstrap.sh approle ROLE_ID`: the fleet host's one unwrap. A stub
# curl answers sys/wrapping/unwrap from STUB_UNWRAP_CODE/STUB_UNWRAP_BODY and
# records its argv and the header file it was handed (scripts/test-bao-fleet.sh
# runs the same mode against a real dev-mode OpenBao).
ASTUB="$TMP/astub"; mkdir -p "$ASTUB"
cat >"$ASTUB/curl" <<'STUB'
#!/bin/sh
printf 'curl %s\n' "$*" >>"$LOG"
out=""; hdr=""
while [ $# -gt 0 ]; do
  case "$1" in
  -o) out="$2"; shift ;;
  -H) case "$2" in @*) hdr="${2#@}" ;; esac; shift ;;
  -w|-X|--connect-timeout|--max-time) shift ;;
  esac
  shift
done
[ -n "$hdr" ] && cp "$hdr" "$LOG.header"
printf '%s' "${STUB_UNWRAP_BODY}" >"$out"
printf '%s' "${STUB_UNWRAP_CODE:-200}"
STUB
chmod +x "$ASTUB/curl"
ROLE_ID="423a2ecd-a9a6-8a5b-00b5-e4188265e173"
WRAP="hvs.CAESIwrapTokenForTheTest0123456789"
SID="5b1c2a3d-0000-4000-8000-1234567890ab"
OK_BODY="{\"data\":{\"secret_id\":\"$SID\",\"secret_id_accessor\":\"acc\"}}"
arun() { # <home> [args...] ; stdin is the token
  local home="$1"
  shift
  : >"$LOG"; rm -f "$LOG.header"
  env -i HOME="$home" USER=tester LOG="$LOG" PATH="$ASTUB:$SYS" BAO_EXEC_ADDR=https://bao.test:8200 \
    STUB_UNWRAP_CODE="${STUB_UNWRAP_CODE:-200}" STUB_UNWRAP_BODY="${STUB_UNWRAP_BODY-$OK_BODY}" \
    "$SYS/sh" "$BOOT" approle "$@" >"$TMP/out" 2>"$TMP/err"
  RC=$?
}
for tool in stat chmod mv head; do
  src="$(PATH=/usr/bin:/bin command -v "$tool" || true)"
  [ -n "$src" ] && ln -sf "$src" "$SYS/$tool"
done
H="$TMP/h-approle"; mkdir -p "$H"
CRED="$H/.config/sops-nix/secrets/openbao-approle.json"
arun "$H" "$ROLE_ID" <<<"$WRAP"
t="approle"
if [ "$RC" -eq 0 ] && [ "$(cat "$CRED" 2>/dev/null)" = "{\"role_id\":\"$ROLE_ID\",\"secret_id\":\"$SID\"}" ]; then
  pass "$t: writes {role_id, secret_id} to the bao-exec default path"
else
  fail "$t: credential" "exit $RC, err $(cat "$TMP/err"), file $(cat "$CRED" 2>&1)"
fi
[ "$(stat -c %a "$CRED" 2>/dev/null)" = 600 ] && [ "$(stat -c %a "$(dirname "$CRED")")" = 700 ] &&
  pass "$t: file 0600 in a directory created 0700" ||
  fail "$t: modes" "file $(stat -c %a "$CRED" 2>&1), dir $(stat -c %a "$(dirname "$CRED")" 2>&1)"
grep -q 'https://bao.test:8200/v1/sys/wrapping/unwrap' "$LOG" && ! grep -qF "$WRAP" "$LOG" &&
  [ "$(cat "$LOG.header" 2>/dev/null)" = "X-Vault-Token: $WRAP" ] &&
  pass "$t: one POST to sys/wrapping/unwrap, token only in a header file, never in argv" ||
  fail "$t: curl" "log [$(cat "$LOG")]"
! grep -qF "$SID" "$TMP/out" "$TMP/err" && ! grep -qF "$WRAP" "$TMP/out" "$TMP/err" &&
  pass "$t: prints neither the SecretID nor the token" || fail "$t: printed a secret" "$(cat "$TMP/out" "$TMP/err")"
[ -z "$(ls -A "$H/.config/sops-nix/secrets" | grep -v '^openbao-approle.json$')" ] &&
  pass "$t: leaves no temp file beside the credential" || fail "$t: leftovers" "$(ls -A "$H/.config/sops-nix/secrets")"

before="$(cat "$CRED")"
arun "$H" "$ROLE_ID" </dev/null
[ "$RC" -eq 0 ] && [ ! -s "$LOG" ] && [ "$(cat "$CRED")" = "$before" ] && grep -q 'nothing unwrapped' "$TMP/out" &&
  pass "$t: second run with the same RoleID: exit 0, no unwrap, file unchanged" ||
  fail "$t: idempotence" "exit $RC, log [$(cat "$LOG")], out $(cat "$TMP/out")"

arun "$H" "00000000-0000-4000-8000-000000000000" <<<"$WRAP"
[ "$RC" -eq 1 ] && [ ! -s "$LOG" ] && [ "$(cat "$CRED")" = "$before" ] && grep -q 'refusing to replace' "$TMP/err" &&
  pass "$t: another RoleID is refused without --force, nothing unwrapped" ||
  fail "$t: overwrite refusal" "exit $RC, log [$(cat "$LOG")], err $(cat "$TMP/err")"

H2="$TMP/h-approle-bad"; mkdir -p "$H2"
bad_ok=1
for rid in fleet-host-host-0001 'a"b-c-d-e-f-g' short ''; do
  arun "$H2" "$rid" <<<"$WRAP"
  { [ "$RC" -ne 0 ] && [ ! -s "$LOG" ]; } || bad_ok=0
done
[ "$bad_ok" = 1 ] && [ ! -e "$H2/.config/sops-nix" ] &&
  pass "$t: a role name, a quote, a short or empty RoleID is refused before any call" ||
  fail "$t: RoleID validation" "log [$(cat "$LOG")], err $(cat "$TMP/err")"

STUB_UNWRAP_CODE=400 STUB_UNWRAP_BODY='{"errors":["wrapping token is not valid or does not exist"]}' arun "$H2" "$ROLE_ID" <<<"$WRAP"
[ "$RC" -eq 1 ] && [ ! -e "$H2/.config/sops-nix/secrets/openbao-approle.json" ] &&
  grep -q 'HTTP 400' "$TMP/err" && grep -q 'not valid or does not exist' "$TMP/err" &&
  pass "$t: a spent token (HTTP 400) fails with the server's reason and writes no file" ||
  fail "$t: spent token" "exit $RC, err $(cat "$TMP/err")"

# (9) Static rules: POSIX sh shebang, no xtrace, install.sh delegates.
if head -n1 "$BOOT" | grep -qx '#!/bin/sh' && ! grep -qE '^[^#]*set -[a-z]*x' "$BOOT"; then
  pass "static: #!/bin/sh and no set -x"
else
  fail "static" "shebang or xtrace"
fi
if grep -q 'scripts/bootstrap.sh' "$REPO/install.sh" &&
  ! grep -qE 'install\.determinate\.systems|nixos\.org/nix/install' "$REPO/install.sh"; then
  pass "static: install.sh calls bootstrap.sh and fetches no installer itself"
else
  fail "static" "install.sh still bootstraps Nix on its own"
fi

echo "---"
echo "$PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
