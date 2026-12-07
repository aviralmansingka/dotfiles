#!/usr/bin/env bash
# Paths: scripts/test-nix-layers.sh scripts/nix-profile-dump nix/** flake.nix flake.lock tests/nix-baseline/** tests/stubs/** zsh/** pi/.pi/agent/** agents/.agents/skills/** rex/.config/rex/** secrets/** terminfo/** rataflow/** tasktrace/** scripts/tb-vim/** docs/ci-tests/nix-layers.md
#
# nix-layers suite: what each Home Manager layer of the flake may and may not
# carry, proved by evaluation (nothing is built or realised). One mode per
# layer; today there is `core` (nix/modules/core, imported by every output):
#
#   (a) every homeConfigurations output evaluates its activation package
#       drvPath on its own system, the aarch64-darwin MacBook included, so a
#       package that does not exist for one platform fails here rather than at
#       a switch;
#   (b) the core layer alone (`fleet.layers.core.<system>`: sops-nix's option
#       set, nix/modules/core and a placeholder identity) declares no systemd
#       user unit and no launchd agent beyond what bare Home Manager declares
#       (`fleet.layers.base`), no sops secret, and no string under /home,
#       /Users or /usr/local in its session variables, PATH, files, activation
#       scripts or shell text;
#   (c) the core package set is a subset of every output's packages.
#
# Which rex: the flake's `rex` input may be unreachable (offline, sandboxed,
# CI). The rule lives in scripts/nix-profile-dump and is applied through its
# `--rex-args` entry point, so both scripts always evaluate the same flake.
#
#   default   no nix/jq/uv -> SKIP, exit 0
#   STRICT=1  no nix/jq/uv -> FAIL, exit 1
#
# Usage: scripts/test-nix-layers.sh [core]   (exit 0 pass/skip, 1 fail, 2 usage)
set -uo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
STRICT="${STRICT:-0}"
# No argument runs every mode (CI runs it that way); there is one mode today.
MODE="${1:-core}"

case "$MODE" in
  core) ;;
  *)
    echo "usage: scripts/test-nix-layers.sh [core]" >&2
    exit 2
    ;;
esac

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS $*"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL $*"; }

NIX="$(command -v nix || true)"
[ -n "$NIX" ] || { [ -x /nix/var/nix/profiles/default/bin/nix ] && NIX=/nix/var/nix/profiles/default/bin/nix; } || true
missing=""
[ -n "$NIX" ] || missing="nix"
command -v jq >/dev/null 2>&1 || missing="${missing:+$missing, }jq"
command -v uv >/dev/null 2>&1 || missing="${missing:+$missing, }uv (scripts/nix-profile-dump)"
if [ -n "$missing" ]; then
  if [ "$STRICT" = 1 ]; then
    echo "FAIL nix-layers: missing $missing (STRICT=1)"
    exit 1
  fi
  echo "SKIP nix-layers: missing $missing"
  exit 0
fi

tmp="$(mktemp -d "${TMPDIR:-/tmp}/nix-layers-test.XXXXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT
cd "$REPO" || exit 1

# The rex choice, from the one place that owns it (it prints its own notice).
if ! "$REPO/scripts/nix-profile-dump" --rex-args >"$tmp/rex-args" 2>"$tmp/rex-notice"; then
  grep -v 'UV_NATIVE_TLS' "$tmp/rex-notice" >&2
  fail "rex-args: scripts/nix-profile-dump --rex-args failed"
  exit 1
fi
grep -v 'UV_NATIVE_TLS' "$tmp/rex-notice" >&2
mapfile -t REX_ARGS <"$tmp/rex-args"

# nix_eval <out> <installable> <apply>: JSON on <out>, stderr kept for a failure.
nix_eval() {
  "$NIX" --extra-experimental-features "nix-command flakes" eval --json \
    --no-write-lock-file "${REX_ARGS[@]}" "$REPO#$2" --apply "$3" >"$1" 2>"$1.err"
}
# The last error line nix printed, for a one-line FAIL reason.
nix_error() { grep -E '^error:|^ +error:' "$1.err" | tail -1 | sed -E 's/^ *error: *//'; }

# Same package naming as scripts/nix-profile-dump: pname, else the parsed name.
GET_NAME='
  getName = p:
    let r = builtins.tryEval (if builtins.isAttrs p
      then (if p ? pname then p.pname else (builtins.parseDrvName p.name).name)
      else toString p);
    in if r.success then toString r.value else "<unevaluable>";'

OUTPUT_APPLY="hc: let $GET_NAME in {
  system = hc.pkgs.stdenv.hostPlatform.system;
  drvPath = hc.activationPackage.drvPath;
  packages = map getName hc.config.home.packages;
}"

LAYER_APPLY="ls: let
  $GET_NAME
  inherit (builtins) attrNames concatMap filter isString mapAttrs toString;
  kinds = [ \"services\" \"timers\" \"sockets\" \"paths\" \"targets\" \"slices\" \"mounts\" \"automounts\" ];
  units = hc: concatMap (k: map (n: \"\${n}.\${builtins.substring 0 (builtins.stringLength k - 1) k}\")
    (attrNames ((hc.config.systemd.user or { }).\${k} or { }))) kinds;
  agents = hc: attrNames (hc.config.launchd.agents or { });
  str = where: value: { inherit where; value = toString value; };
  strings = c:
    map (n: str \"home.sessionVariables.\${n}\" c.home.sessionVariables.\${n}) (attrNames c.home.sessionVariables)
    ++ map (p: str \"home.sessionPath\" p) c.home.sessionPath
    ++ concatMap (n: map (p: str \"home.sessionSearchVariables.\${n}\" p) c.home.sessionSearchVariables.\${n})
         (attrNames c.home.sessionSearchVariables)
    ++ map (n: str \"home.shellAliases.\${n}\" c.home.shellAliases.\${n}) (attrNames c.home.shellAliases)
    ++ concatMap (n: let f = c.home.file.\${n}; in
         [ (str \"home.file.\${n}.target\" f.target) ]
         ++ (if f.text == null then [ ] else [ (str \"home.file.\${n}.text\" f.text) ]))
       (attrNames c.home.file)
    ++ map (n: str \"home.activation.\${n}\" c.home.activation.\${n}.data) (attrNames c.home.activation)
    ++ concatMap (o: let v = c.programs.zsh.\${o} or null; in if isString v then [ (str \"programs.zsh.\${o}\" v) ] else [ ])
         [ \"initContent\" \"envExtra\" \"profileExtra\" \"loginExtra\" \"logoutExtra\" ]
    ++ map (n: str \"programs.zsh.shellAliases.\${n}\" c.programs.zsh.shellAliases.\${n})
         (attrNames c.programs.zsh.shellAliases);
  layer = system: let core = ls.core.\${system}; base = ls.base.\${system}; in {
    packages = map getName core.config.home.packages;
    units = filter (u: !(builtins.elem u (units base))) (units core);
    agents = filter (a: !(builtins.elem a (agents base))) (agents core);
    secrets = attrNames (core.config.sops.secrets or { });
    strings = strings core.config;
  };
in layer"

started="$(date +%s)"

# Every evaluation runs at once: the core layer per system, and each output on
# its own, so a failure names the system or the output with its error.
mapfile -t systems < <("$NIX" --extra-experimental-features "nix-command flakes" eval --json \
  --no-write-lock-file "${REX_ARGS[@]}" "$REPO#fleet.layers.core" --apply builtins.attrNames 2>/dev/null |
  jq -r '.[]')
declare -A layer_pid=()
for sys in "${systems[@]}"; do
  nix_eval "$tmp/layer.$sys.json" fleet.layers "ls: ($LAYER_APPLY) ls \"$sys\"" &
  layer_pid[$sys]=$!
done
mapfile -t outputs < <("$NIX" --extra-experimental-features "nix-command flakes" eval --json \
  --no-write-lock-file "${REX_ARGS[@]}" "$REPO#homeConfigurations" --apply builtins.attrNames 2>/dev/null |
  jq -r '.[]')
declare -A out_pid=()
for o in "${outputs[@]}"; do
  nix_eval "$tmp/out.$o.json" "homeConfigurations.\"$o\"" "$OUTPUT_APPLY" &
  out_pid[$o]=$!
done

# --- (b) the core layer alone ------------------------------------------------
if [ "${#systems[@]}" -eq 0 ]; then
  fail "core layer: fleet.layers.core lists no system (or does not evaluate)"
fi
for sys in "${systems[@]}"; do
  L="$tmp/layer.$sys.json"
  if ! wait "${layer_pid[$sys]}"; then
    fail "core/$sys: the core layer does not evaluate: $(nix_error "$L")"
    rm -f "$L"
    continue
  fi
  got="$(jq -r '.units | join(", ")' "$L")"
  if [ -z "$got" ]; then pass "core/$sys: no systemd user unit"; else fail "core/$sys: declares systemd user unit(s): $got"; fi
  got="$(jq -r '.agents | join(", ")' "$L")"
  if [ -z "$got" ]; then pass "core/$sys: no launchd agent"; else fail "core/$sys: declares launchd agent(s): $got"; fi
  got="$(jq -r '.secrets | join(", ")' "$L")"
  if [ -z "$got" ]; then pass "core/$sys: no sops secret"; else fail "core/$sys: declares sops secret(s): $got"; fi
  # A host path is an absolute path that starts at /home, /Users or
  # /usr/local: the slash may not follow a name character, so a store path
  # such as /nix/store/<hash>-home-manager-files never matches.
  jq -r '
    .strings[] | .where as $w | .value | split("\n")[]
    | select(test("(^|[^A-Za-z0-9._+-])/(home|Users|usr/local)(/|[^A-Za-z0-9._+-]|$)"))
    | "\($w): \(.)"' "$L" >"$tmp/hostpaths.$sys"
  n="$(jq '.strings | length' "$L")"
  if [ -s "$tmp/hostpaths.$sys" ]; then
    fail "core/$sys: names a host path ($(wc -l <"$tmp/hostpaths.$sys") line(s)):"
    sed 's/^/       /' "$tmp/hostpaths.$sys" | head -20
  else
    pass "core/$sys: no string under /home, /Users or /usr/local ($n strings scanned)"
  fi
done

# --- (a) every output's activation package, on its own system ----------------
if [ "${#outputs[@]}" -eq 0 ]; then
  fail "outputs: homeConfigurations lists no output (or does not evaluate)"
fi
for o in "${outputs[@]}"; do
  if wait "${out_pid[$o]}"; then
    sys="$(jq -r .system "$tmp/out.$o.json")"
    pass "drvPath $o ($sys): $(jq -r .drvPath "$tmp/out.$o.json")"
  else
    fail "drvPath $o: $(nix_error "$tmp/out.$o.json")"
    rm -f "$tmp/out.$o.json"
  fi
done

# --- (c) core packages are a subset of every output's ------------------------
for o in "${outputs[@]}"; do
  [ -s "$tmp/out.$o.json" ] || { fail "subset $o: no package list (its evaluation failed above)"; continue; }
  sys="$(jq -r .system "$tmp/out.$o.json")"
  L="$tmp/layer.$sys.json"
  [ -s "$L" ] || { fail "subset $o: no core layer evaluated for $sys (fleet.layers.core.$sys)"; continue; }
  lacking="$(jq -rn --slurpfile l "$L" --slurpfile out "$tmp/out.$o.json" \
    '($l[0].packages | unique) - ($out[0].packages | unique) | join(", ")')"
  count="$(jq -r '.packages | unique | length' "$L")"
  if [ -z "$lacking" ]; then
    pass "subset $o: all $count core packages present"
  else
    fail "subset $o: lacks core package(s): $lacking"
  fi
done

echo "nix-layers $MODE: $PASS passed, $FAIL failed in $(($(date +%s) - started)) s"
[ "$FAIL" -eq 0 ]
