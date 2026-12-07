#!/usr/bin/env bash
# Paths: scripts/test-nix-layers.sh scripts/nix-profile-dump nix/** flake.nix flake.lock tests/nix-baseline/** tests/stubs/** zsh/** pi/.pi/agent/** agents/.agents/skills/** rex/.config/rex/** secrets/** terminfo/** rataflow/** tasktrace/** scripts/tb-vim/** docs/ci-tests/nix-layers.md
#
# nix-layers suite: what each Home Manager layer of the flake may and may not
# carry, proved by evaluation (nothing is built or realised). Three modes.
#
# `core` (nix/modules/core, imported by every output):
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
# `layers` (the Linux stack in nix/lib/fleet.nix: homelab = core + linux +
# workstation + control-plane, devbox = core + linux + workstation):
#
#   (1) homelab's dump (scripts/nix-profile-dump) equals its baseline,
#       tests/nix-baseline/remote.json, plus the S02 additions and the S04
#       session-variable rename (FLEET_PROFILE -> FLEET_HOST_CLASS) and
#       nothing else, and approved-deltas.json approves exactly that for it:
#       no unit, secret, file or package moved on the homelab;
#   (2) devbox's package set equals homelab's minus the control-plane
#       packages, i.e. the packages `fleet.layers.control-plane` has and
#       `fleet.layers.workstation` has not (derived, never listed here);
#   (3) devbox evaluates no OpenBao, fleet-provision or semianalysis-sync unit,
#       no unit and no sops secret the control-plane layer declares, and no
#       user unit with a WantedBy; the workstation layer itself gives no unit
#       a WantedBy;
#   (4) homelab evaluates every Pi daemon (pi-stt-worker, pi-telegram,
#       pi-whatsapp, whatsapp-bridge, vault-auto-sync) with WantedBy
#       default.target.
#
# `fleet` (homeConfigurations.fleet = core + linux + fleet, user ubuntu):
#
#   (F1) no systemd user unit beyond bare Home Manager's (`fleet.layers.base`)
#        except Rex's two, rex.service and rex-serve.service;
#   (F2) no package outside core + linux + fleet (`fleet.layers.fleet`,
#        derived by evaluation), and none of the packages the workstation or
#        control-plane layer adds;
#   (F3) no sops secret and no sops.defaultSopsFile;
#   (F4) no CUDA path: nothing matching "cuda" in session variables, PATH,
#        search variables (LD_LIBRARY_PATH) or package names;
#   (F5) Rex on 127.0.0.1:7297 behind tailscale serve on 443, as this
#        repository configures it: programs.rex and services.rex enabled,
#        Rex's embedded Tailscale off, extraListen exactly 127.0.0.1:7297,
#        rex.service and rex-serve.service WantedBy default.target,
#        rex-serve ordered after rex.service, its ExecStart the fleet layer's
#        serve script, and that script running
#        `tailscale serve --bg --https=443 http://127.0.0.1:7297` (no funnel).
#        What the real Rex module renders from services.rex (the server's own
#        command line) is not visible here when the rex input is the stub.
#
# Which rex: the flake's `rex` input may be unreachable (offline, sandboxed,
# CI). The rule lives in scripts/nix-profile-dump and is applied through its
# `--rex-args` entry point, so both scripts always evaluate the same flake.
#
#   default   no nix/jq/uv -> SKIP, exit 0
#   STRICT=1  no nix/jq/uv -> FAIL, exit 1
#
# Usage: scripts/test-nix-layers.sh [core] [layers] [fleet]
#   no argument runs every mode (CI runs it that way)
#   exit 0 pass/skip, 1 fail, 2 usage
set -uo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
STRICT="${STRICT:-0}"
# No argument runs every mode (CI runs it that way).
ALL_MODES=(core layers fleet)
[ "$#" -gt 0 ] || set -- "${ALL_MODES[@]}"
RUN_CORE=0
RUN_LAYERS=0
RUN_FLEET=0
for m in "$@"; do
  case "$m" in
    core) RUN_CORE=1 ;;
    layers) RUN_LAYERS=1 ;;
    fleet) RUN_FLEET=1 ;;
    *)
      echo "usage: scripts/test-nix-layers.sh [core] [layers] [fleet]" >&2
      exit 2
      ;;
  esac
done
MODE="$*"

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

# --- layers mode --------------------------------------------------------------
# The S02 additions and the S04 rename of the FLEET_PROFILE session variable
# (to FLEET_HOST_CLASS, same value) are the only differences the homelab may
# have from its baseline (remote.json, taken before the layer split). A step
# that changes the homelab on purpose re-baselines it and updates this pin with
# it.
HOMELAB_BASELINE=tests/nix-baseline/remote.json
HOMELAB_DELTA='{"from":"remote","add":{"packages":["google-cloud-sdk"],"sessionVariables":{"FLEET_HOST_CLASS":"remote"}},"remove":{"homeFiles":[".agents/skills/terminal-browser"],"sessionVariables":["FLEET_PROFILE"]}}'
PI_DAEMONS=(pi-stt-worker pi-telegram pi-whatsapp whatsapp-bridge vault-auto-sync)

# What a layer stack declares on x86_64-linux: package names, every systemd
# user unit with its WantedBy, and sops secret names.
STACK_APPLY="ls: let
  $GET_NAME
  inherit (builtins) attrNames concatMap listToAttrs map substring stringLength;
  kinds = [ \"services\" \"timers\" \"sockets\" \"paths\" \"targets\" \"slices\" \"mounts\" \"automounts\" ];
  units = hc: let su = hc.config.systemd.user or { }; in listToAttrs (concatMap (k:
    let set = su.\${k} or { }; kind = substring 0 (stringLength k - 1) k; in
    map (n: { name = \"\${n}.\${kind}\"; value = map toString ((set.\${n}.Install or { }).WantedBy or [ ]); })
      (attrNames set)) kinds);
  stack = hc: {
    packages = map getName hc.config.home.packages;
    units = units hc;
    secrets = attrNames (hc.config.sops.secrets or { });
  };
in { workstation = stack ls.workstation.x86_64-linux; controlPlane = stack ls.\"control-plane\".x86_64-linux; }"

# --- fleet mode ---------------------------------------------------------------
# The Rex endpoint the fleet output must publish. Pinned here, not read from the
# module: the check is that the module still says this.
FLEET_REX_LISTEN=127.0.0.1:7297
FLEET_SERVE_PORT=443
FLEET_REX_UNITS='["rex-serve.service","rex.service"]'

# What homeConfigurations.fleet evaluates to: units with WantedBy, package
# names, sops secrets and file, every session string a CUDA path could hide
# in, and the Rex settings this repository makes.
FLEET_APPLY="hc: let
  $GET_NAME
  inherit (builtins) attrNames concatMap listToAttrs map substring stringLength toString;
  c = hc.config;
  kinds = [ \"services\" \"timers\" \"sockets\" \"paths\" \"targets\" \"slices\" \"mounts\" \"automounts\" ];
  su = c.systemd.user or { };
  units = listToAttrs (concatMap (k:
    let set = su.\${k} or { }; kind = substring 0 (stringLength k - 1) k; in
    map (n: { name = \"\${n}.\${kind}\"; value = map toString ((set.\${n}.Install or { }).WantedBy or [ ]); })
      (attrNames set)) kinds);
  serve = su.services.rex-serve or null;
  r = c.fleet.rex or null;
in {
  packages = map getName c.home.packages;
  inherit units;
  secrets = attrNames (c.sops.secrets or { });
  # The option has no default: reading it unset throws, which means unset.
  defaultSopsFile = let f = builtins.tryEval (c.sops.defaultSopsFile or null); in
    if f.success && f.value != null then toString f.value else null;
  strings =
    map (n: \"home.sessionVariables.\${n}=\${toString c.home.sessionVariables.\${n}}\") (attrNames c.home.sessionVariables)
    ++ map (p: \"home.sessionPath=\${p}\") c.home.sessionPath
    ++ concatMap (n: map (p: \"home.sessionSearchVariables.\${n}=\${p}\") c.home.sessionSearchVariables.\${n})
         (attrNames c.home.sessionSearchVariables)
    ++ map (p: \"home.packages=\${getName p}\") c.home.packages;
  rex = {
    programs = c.programs.rex.enable or false;
    enable = c.services.rex.enable or false;
    tailscale = (c.services.rex.tailscale or { }).enable or null;
    extraListen = c.services.rex.extraListen or null;
    allowAnonymous = c.services.rex.allowAnonymous or null;
    layer = if r == null then null else {
      inherit (r) listenAddress servePort;
      serveStart = toString r.serveStart;
      serveText = r.serveStart.text or null;
      serveStop = toString r.serveStop;
      stopText = r.serveStop.text or null;
    };
    serve = if serve == null then null else {
      execStart = map toString (if builtins.isList serve.Service.ExecStart then serve.Service.ExecStart else [ serve.Service.ExecStart ]);
      execStop = toString (serve.Service.ExecStop or \"\");
      after = serve.Unit.After or [ ];
    };
  };
}"

# The stacks the fleet output is measured against, on x86_64-linux.
FLEET_STACKS_APPLY="ls: let
  $GET_NAME
  inherit (builtins) attrNames concatMap substring stringLength;
  kinds = [ \"services\" \"timers\" \"sockets\" \"paths\" \"targets\" \"slices\" \"mounts\" \"automounts\" ];
  units = hc: let su = hc.config.systemd.user or { }; in concatMap (k:
    map (n: \"\${n}.\${substring 0 (stringLength k - 1) k}\") (attrNames (su.\${k} or { }))) kinds;
  stack = hc: { packages = map getName hc.config.home.packages; units = units hc; };
  x = \"x86_64-linux\";
in {
  base = stack ls.base.\${x};
  linux = stack ls.linux.\${x};
  workstation = stack ls.workstation.\${x};
  controlPlane = stack ls.\"control-plane\".\${x};
  fleet = stack ls.fleet.\${x};
}"

# jq: apply an approved-deltas entry to a dump (lists: add/remove entries,
# maps: add/replace keys, remove keys), the rule scripts/nix-profile-dump uses.
JQ_APPLY='
  def apply($d):
    reduce (($d.add // {}) | to_entries[]) as $e (.;
      if (.[$e.key] | type) == "array" then .[$e.key] = ((.[$e.key] + $e.value) | unique)
      else .[$e.key] += $e.value end)
    | reduce (($d.remove // {}) | to_entries[]) as $e (.;
      if (.[$e.key] | type) == "array" then .[$e.key] -= $e.value
      else .[$e.key] |= with_entries(select(.key as $k | ($e.value | index($k)) | not)) end);'

started="$(date +%s)"
if [ "$RUN_CORE" = 1 ]; then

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
fi

if [ "$RUN_LAYERS" = 1 ]; then
  "$REPO/scripts/nix-profile-dump" homelab devbox >"$tmp/dump.json" 2>"$tmp/dump.json.err" &
  dump_pid=$!
  nix_eval "$tmp/stacks.json" fleet.layers "$STACK_APPLY" &
  stacks_pid=$!
fi

if [ "$RUN_FLEET" = 1 ]; then
  nix_eval "$tmp/fleet.json" homeConfigurations.fleet "$FLEET_APPLY" &
  fleet_pid=$!
  nix_eval "$tmp/fleet-stacks.json" fleet.layers "$FLEET_STACKS_APPLY" &
  fleet_stacks_pid=$!
fi

if [ "$RUN_CORE" = 1 ]; then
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
fi

if [ "$RUN_LAYERS" = 1 ]; then
  layers_ok=1
  if ! wait "$dump_pid"; then
    fail "layers: scripts/nix-profile-dump homelab devbox failed: $(grep -vE 'UV_NATIVE_TLS|rex = ' "$tmp/dump.json.err" | grep -E 'error' | tail -1)"
    layers_ok=0
  fi
  if ! wait "$stacks_pid"; then
    fail "layers: fleet.layers.{workstation,control-plane}.x86_64-linux do not evaluate: $(nix_error "$tmp/stacks.json")"
    layers_ok=0
  fi
fi

if [ "$RUN_LAYERS" = 1 ] && [ "$layers_ok" = 1 ]; then
  D="$tmp/dump.json"
  ST="$tmp/stacks.json"

  # --- (1) homelab = its baseline + the S02 additions, nothing else ----------
  jq -rn --slurpfile base "$HOMELAB_BASELINE" --slurpfile dump "$D" --argjson delta "$HOMELAB_DELTA" "$JQ_APPLY"'
    ($base[0] | apply($delta)) as $want | $dump[0].homelab as $got
    | ($want | keys) + ($got | keys) | unique[] as $cat
    | select($want[$cat] != $got[$cat])
    | if ($want[$cat] | type) == "array" then
        (($got[$cat] - $want[$cat])[] | "\($cat): + \(.)"), (($want[$cat] - $got[$cat])[] | "\($cat): - \(.)")
      else
        (($want[$cat] + $got[$cat]) | keys[]) as $k | select($want[$cat][$k] != $got[$cat][$k])
        | "\($cat): \($k): \($want[$cat][$k] | tojson) -> \($got[$cat][$k] | tojson)"
      end' >"$tmp/homelab.diff"
  if [ -s "$tmp/homelab.diff" ]; then
    fail "(1) homelab differs from $HOMELAB_BASELINE + the S02 additions and the S04 rename ($(wc -l <"$tmp/homelab.diff") line(s)):"
    sed 's/^/       /' "$tmp/homelab.diff" | head -20
  else
    pass "(1) homelab dump = $HOMELAB_BASELINE + the S02 additions and the S04 rename, nothing else"
  fi
  approved="$(jq -c '.outputs.homelab // null' tests/nix-baseline/approved-deltas.json)"
  if jq -en --argjson a "$approved" --argjson b "$HOMELAB_DELTA" '$a == $b' >/dev/null; then
    pass "(1) approved-deltas.json approves the S02 additions and the S04 rename for homelab and nothing more"
  else
    fail "(1) approved-deltas.json outputs.homelab is $approved, expected $HOMELAB_DELTA"
  fi

  # --- (2) devbox packages = homelab's minus the control-plane layer's -------
  cp_pkgs="$(jq -c '(.controlPlane.packages | unique) - (.workstation.packages | unique)' "$ST")"
  if [ "$cp_pkgs" = "[]" ]; then
    fail "(2) the control-plane layer adds no package (fleet.layers.control-plane vs workstation): nothing to measure"
  else
    jq -rn --slurpfile d "$D" --argjson cp "$cp_pkgs" '
      ($d[0].homelab.packages - $cp) as $want | $d[0].devbox.packages as $got
      | (($got - $want)[] | "+ \(.)"), (($want - $got)[] | "- \(.)")' >"$tmp/pkgs.diff"
    if [ -s "$tmp/pkgs.diff" ]; then
      fail "(2) devbox packages != homelab minus control-plane [$(jq -r 'join(", ")' <<<"$cp_pkgs")]: $(paste -sd' ' "$tmp/pkgs.diff")"
    else
      pass "(2) devbox packages = homelab minus control-plane ($(jq -r 'join(", ")' <<<"$cp_pkgs"))"
    fi
  fi

  # --- (3) devbox carries nothing of the control plane ------------------------
  for pat in openbao fleet-provision semianalysis-sync; do
    got="$(jq -r --arg p "$pat" '.devbox.systemdUserUnits | keys | map(select(startswith($p))) | join(", ")' "$D")"
    if [ -z "$got" ]; then pass "(3) devbox: no $pat unit"; else fail "(3) devbox: declares $pat unit(s): $got"; fi
  done
  got="$(jq -r --slurpfile st "$ST" '
    (($st[0].controlPlane.units | keys) - ($st[0].workstation.units | keys)) as $cp
    | .devbox.systemdUserUnits | keys | map(select(. as $u | $cp | index($u))) | join(", ")' "$D")"
  cp_units="$(jq -r '(.controlPlane.units | keys) - (.workstation.units | keys) | length' "$ST")"
  if [ -z "$got" ]; then pass "(3) devbox: none of the $cp_units units the control-plane layer declares"; else fail "(3) devbox: declares control-plane unit(s): $got"; fi
  got="$(jq -r --slurpfile st "$ST" '
    ($st[0].controlPlane.secrets - $st[0].workstation.secrets) as $cp
    | .devbox.sopsSecrets | keys | map(select(. as $s | $cp | index($s))) | join(", ")' "$D")"
  cp_secrets="$(jq -r '.controlPlane.secrets - .workstation.secrets | length' "$ST")"
  if [ -z "$got" ]; then pass "(3) devbox: none of the $cp_secrets sops secrets the control-plane layer declares"; else fail "(3) devbox: declares control-plane sops secret(s): $got"; fi
  got="$(jq -r '.devbox.systemdUserUnits | to_entries | map(select(.value | length > 0) | "\(.key) (WantedBy \(.value | join(" ")))") | join(", ")' "$D")"
  if [ -z "$got" ]; then pass "(3) devbox: no user unit has a WantedBy"; else fail "(3) devbox: user unit(s) with a WantedBy: $got"; fi
  got="$(jq -r '.workstation.units | to_entries | map(select(.value | length > 0) | "\(.key) (WantedBy \(.value | join(" ")))") | join(", ")' "$ST")"
  if [ -z "$got" ]; then pass "(3) workstation layer: no user unit has a WantedBy"; else fail "(3) workstation layer: user unit(s) with a WantedBy: $got"; fi

  # --- (4) homelab runs every Pi daemon --------------------------------------
  for d in "${PI_DAEMONS[@]}"; do
    w="$(jq -r --arg u "$d.service" '.homelab.systemdUserUnits[$u] // empty | join(" ")' "$D")"
    if ! jq -e --arg u "$d.service" '.homelab.systemdUserUnits | has($u)' "$D" >/dev/null; then
      fail "(4) homelab: no $d.service unit"
    elif [[ " $w " == *" default.target "* ]]; then
      pass "(4) homelab: $d.service WantedBy default.target"
    else
      fail "(4) homelab: $d.service WantedBy [${w}], expected default.target"
    fi
  done
fi

if [ "$RUN_FLEET" = 1 ]; then
  fleet_ok=1
  if ! wait "$fleet_pid"; then
    fail "fleet: homeConfigurations.fleet does not evaluate: $(nix_error "$tmp/fleet.json")"
    fleet_ok=0
  fi
  if ! wait "$fleet_stacks_pid"; then
    fail "fleet: fleet.layers.{base,linux,workstation,control-plane,fleet}.x86_64-linux do not evaluate: $(nix_error "$tmp/fleet-stacks.json")"
    fleet_ok=0
  fi
fi

if [ "$RUN_FLEET" = 1 ] && [ "$fleet_ok" = 1 ]; then
  F="$tmp/fleet.json"
  FS="$tmp/fleet-stacks.json"

  # --- (F1) no user unit but Rex's -------------------------------------------
  extra="$(jq -r --slurpfile st "$FS" --argjson rex "$FLEET_REX_UNITS" '
    .units | keys | map(select(. as $u | ($st[0].base.units | index($u)) == null and ($rex | index($u)) == null))
    | join(", ")' "$F")"
  missing="$(jq -r --argjson rex "$FLEET_REX_UNITS" '.units as $u | $rex | map(. as $k | select(($u | has($k)) | not)) | join(", ")' "$F")"
  if [ -n "$extra" ]; then
    fail "(F1) fleet: user unit(s) other than Rex's: $extra"
  elif [ -n "$missing" ]; then
    fail "(F1) fleet: Rex unit(s) missing: $missing"
  else
    pass "(F1) fleet: no user unit beyond bare Home Manager's except $(jq -r 'join(" and ")' <<<"$FLEET_REX_UNITS")"
  fi

  # --- (F2) no package outside core + linux + fleet --------------------------
  outside="$(jq -r --slurpfile st "$FS" '(.packages | unique) - ($st[0].fleet.packages | unique) | join(", ")' "$F")"
  if [ -z "$outside" ]; then
    pass "(F2) fleet: no package outside core + linux + fleet ($(jq -r '.packages | unique | length' "$F") packages, fleet.layers.fleet)"
  else
    fail "(F2) fleet: package(s) outside core + linux + fleet: $outside"
  fi
  foreign="$(jq -r --slurpfile st "$FS" '
    ((($st[0].workstation.packages | unique) - ($st[0].linux.packages | unique))
     + (($st[0].controlPlane.packages | unique) - ($st[0].workstation.packages | unique))) as $other
    | .packages | unique | map(select(. as $p | $other | index($p))) | join(", ")' "$F")"
  other="$(jq -r '((((.workstation.packages | unique) - (.linux.packages | unique)) + ((.controlPlane.packages | unique) - (.workstation.packages | unique))) | unique | join(", "))' "$FS")"
  if [ -z "$other" ]; then
    fail "(F2) the workstation and control-plane layers add no package: nothing to measure"
  elif [ -z "$foreign" ]; then
    pass "(F2) fleet: none of the workstation or control-plane layers' packages ($other)"
  else
    fail "(F2) fleet: carries workstation/control-plane package(s): $foreign"
  fi

  # --- (F3) no sops secret ----------------------------------------------------
  got="$(jq -r '.secrets | join(", ")' "$F")"
  if [ -z "$got" ]; then pass "(F3) fleet: no sops secret"; else fail "(F3) fleet: declares sops secret(s): $got"; fi
  got="$(jq -r '.defaultSopsFile // empty' "$F")"
  if [ -z "$got" ]; then pass "(F3) fleet: no sops.defaultSopsFile"; else fail "(F3) fleet: sops.defaultSopsFile = $got"; fi

  # --- (F4) no CUDA path -------------------------------------------------------
  got="$(jq -r '.strings | map(select(test("cuda"; "i"))) | join(", ")' "$F")"
  if [ -z "$got" ]; then
    pass "(F4) fleet: no CUDA path ($(jq -r '.strings | length' "$F") session strings and package names scanned)"
  else
    fail "(F4) fleet: CUDA path(s): $got"
  fi

  # --- (F5) Rex on 127.0.0.1:7297 behind tailscale serve on 443 ----------------
  rex_check() { # <label> <jq boolean over .rex>
    if jq -e --arg l "$FLEET_REX_LISTEN" --argjson p "$FLEET_SERVE_PORT" ".rex | $2" "$F" >/dev/null; then
      pass "(F5) fleet: $1"
    else
      fail "(F5) fleet: $1 (got $(jq -c '.rex | del(.layer.serveText, .layer.stopText)' "$F"))"
    fi
  }
  rex_check "programs.rex and services.rex enabled" '.programs == true and .enable == true'
  rex_check "Rex's embedded Tailscale off (services.rex.tailscale.enable = false)" '.tailscale == false'
  rex_check "services.rex.extraListen = [ \"$FLEET_REX_LISTEN\" ], allowAnonymous on loopback only" \
    '.extraListen == [$l] and .allowAnonymous == true and .layer.listenAddress == $l'
  for u in rex.service rex-serve.service; do
    w="$(jq -r --arg u "$u" '.units[$u] // [] | join(" ")' "$F")"
    if [[ " $w " == *" default.target "* ]]; then pass "(F5) fleet: $u WantedBy default.target"; else fail "(F5) fleet: $u WantedBy [$w], expected default.target"; fi
  done
  rex_check "rex-serve.service ordered after rex.service" '.serve.after | index("rex.service") != null'
  rex_check "rex-serve.service ExecStart is the fleet layer's serve script" \
    '.serve.execStart == [.layer.serveStart] and .layer.servePort == $p'
  rex_check "the serve script runs tailscale serve --bg --https=$FLEET_SERVE_PORT http://$FLEET_REX_LISTEN, no funnel" \
    '(.layer.serveText // "") as $t
     | ($t | test("\"\\$cli\" +serve +--bg +.?--https=\($p).? +.?http://\($l | gsub("\\."; "\\."))/?.?( |\n|$)"))
       and ($t | test("funnel") | not)'
  rex_check "rex-serve.service ExecStop is the fleet layer's stop script, turning off only --https=$FLEET_SERVE_PORT" \
    '.serve.execStop == ("-" + .layer.serveStop)
     and ((.layer.stopText // "") | test("\"\\$cli\" +serve +.?--https=\($p).? +off( |\n|$)"))'
fi

echo "nix-layers $MODE: $PASS passed, $FAIL failed in $(($(date +%s) - started)) s"
[ "$FAIL" -eq 0 ]
