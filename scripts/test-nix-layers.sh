#!/usr/bin/env bash
# Paths: scripts/test-nix-layers.sh scripts/nix-profile-dump nix/** flake.nix flake.lock tests/nix-baseline/** tests/stubs/** zsh/** pi/** agents/** rex/** git/** nvim/** tmux/** starship/** profile/** gh-dash/** tuicr/** ghostty/** aerospace/** secrets/** terminfo/** rataflow/** tasktrace/** scripts/tb-vim/** scripts/playwright-mcp scripts/agent-mcp-merge agent-mcp/** Brewfile docs/ci-tests/nix-layers.md
#
# nix-layers suite: what each Home Manager layer of the flake may and may not
# carry, proved by evaluation (nothing is built or realised). Six modes.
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
#       tests/nix-baseline/remote.json, plus the S02 additions, the S04
#       session-variable rename (FLEET_PROFILE -> FLEET_HOST_CLASS), the S05
#       removal of the stow package, the S06 browser (chromium for
#       google-chrome, CHROME_PATH, the playwright-mcp wrapper) and the
#       dotLinks (its `fleet.links` targets the baseline lacks, derived by
#       evaluation) and nothing else,
#       and approved-deltas.json approves exactly that for it: no unit,
#       secret, other file or package moved on the homelab;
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
# `pi` (every homeConfigurations output):
#
#   (P1) the output installs exactly one Pi, and it is `fleet.pi.package`;
#   (P2) that package is the nix/packages/pi derivation: its src is the
#        flake's nix/packages/pi and its name and version are the flake's
#        `packages.<system>.pi`; an output with no OpenBao KV path installs
#        exactly that drvPath (since openbao-secret-delivery S05 every output
#        but the macbook sets one, and the macbook sets a local env file, so
#        each installs a keyed build of it);
#   (P3) ~/.pi/agent/settings.json and models.json are activation copies:
#        neither is a home.file entry or a dotLink, and the piAgentSettings
#        activation installs each from its store base with the base-hash stamp
#        (the hash it writes is the sha256 of the tracked file).
#
# `links` (every output's `fleet.links`, written by dotLink through
# nix/modules/core/links.nix):
#
#   (L1) macbook, devbox and homelab are live, each with its pinned checkout
#        path: every link leads into that checkout, never /nix/store, and its
#        home.file source is an out-of-store symlink (one `ln -s <target>`);
#   (L2) fleet is pinned: every link leads into /nix/store and its home.file
#        source is that store path itself, not an out-of-store symlink;
#   (L3) devbox and homelab link the same set of targets, and fleet links
#        that set minus exactly .config/git/ssh-rewrite (live hosts only, L6);
#        macbook links the devbox set plus ghostty and aerospace, minus the
#        Rex configs (.config/rex/*, which only the Linux layer links);
#   (L4) the web-fetch extension resolves in pinned mode: on fleet its linked
#        files and the linked node_modules are siblings in the one
#        nix/packages/web-fetch store path (Pi imports an extension from its
#        real path), whose drvPath evaluates;
#   (L5) .agents/skills/terminal-browser (the app's own skill copy, never
#        repo content) is linked on no output;
#   (L6) git's GitHub SSH rewrite reaches the live hosts only: the tracked
#        git/.config/git/config sets user.name, carries no `insteadOf` and
#        includes `ssh-rewrite` by a relative path; git/.config/git/ssh-rewrite
#        carries the `insteadOf`; fleet links the config but not ssh-rewrite,
#        and each live output links both. Then, per output, a temp HOME holding
#        exactly that output's .config/git links (to the store files a pinned
#        link leads to, or the tracked files for a live host's checkout) is
#        asked `git config` for user.name and the url.* keys: every output has
#        the name, the live ones the rewrite, fleet none (and no error).
#
# `browser` (nix-common-core S06: a headless browser for every agent):
#
#   (B1) every Linux output sets CHROME_PATH to <its pkgs.chromium>/bin/chromium,
#        a /nix/store/<hash>-chromium-<version> path, and installs that
#        chromium; none carries google-chrome;
#   (B2) the core layer, on every system, installs no browser (no package
#        named chromium, google-chrome or chrome, or a variant of them) and
#        sets no CHROME_PATH;
#   (B3) macbook sets CHROME_PATH to the Google Chrome app binary, installs no
#        browser from Nix, and the Brewfile keeps the google-chrome cask;
#   (B4) every output installs the playwright-mcp wrapper (its drvPath
#        evaluates), whose script passes --executable-path "$CHROME_PATH";
#        its agentMcpServers activation merges store copies of exactly the
#        tracked agent-mcp/claude.json and agent-mcp/codex.toml, and both
#        name `playwright-mcp` as the server's command.
#
# Which rex: the flake's `rex` input may be unreachable (offline, sandboxed,
# CI). The rule lives in scripts/nix-profile-dump and is applied through its
# `--rex-args` entry point, so both scripts always evaluate the same flake.
#
#   default   no nix/jq/uv -> SKIP, exit 0
#   STRICT=1  no nix/jq/uv -> FAIL, exit 1
#
# Usage: scripts/test-nix-layers.sh [core] [layers] [fleet] [pi] [links] [browser]
#   no argument runs every mode (CI runs it that way)
#   exit 0 pass/skip, 1 fail, 2 usage
set -uo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
STRICT="${STRICT:-0}"
# No argument runs every mode (CI runs it that way).
ALL_MODES=(core layers fleet pi links browser)
[ "$#" -gt 0 ] || set -- "${ALL_MODES[@]}"
RUN_CORE=0
RUN_LAYERS=0
RUN_FLEET=0
RUN_PI=0
RUN_LINKS=0
RUN_BROWSER=0
for m in "$@"; do
  case "$m" in
    core) RUN_CORE=1 ;;
    layers) RUN_LAYERS=1 ;;
    fleet) RUN_FLEET=1 ;;
    pi) RUN_PI=1 ;;
    links) RUN_LINKS=1 ;;
    browser) RUN_BROWSER=1 ;;
    *)
      echo "usage: scripts/test-nix-layers.sh [core] [layers] [fleet] [pi] [links] [browser]" >&2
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
# The S02 additions, the S04 rename of the FLEET_PROFILE session variable (to
# FLEET_HOST_CLASS, same value), the S05 removal of the stow package, the S06
# browser (chromium replaces google-chrome, CHROME_PATH names it, and core's
# playwright-mcp wrapper) and the dotLinks are the only differences the
# homelab may have from its baseline
# (remote.json, taken before the layer split). The dotLinks are not listed
# here: the homeFiles the delta adds are exactly the homelab's `fleet.links`
# targets the baseline lacks, read by evaluation. A step that changes the
# homelab on purpose re-baselines it and updates this pin with it.
HOMELAB_BASELINE=tests/nix-baseline/remote.json
HOMELAB_DELTA='{"from":"remote","add":{"packages":["antigravity-cli","chromium","google-cloud-sdk","playwright-mcp"],"sessionVariables":{"CHROME_PATH":"/nix/store/chromium-156.0.8078.79/bin/chromium","FLEET_HOST_CLASS":"remote"},"sopsSecrets":{"openbao-approle.json":"./secrets/homelab.yaml"}},"remove":{"homeFiles":[".agents/skills/terminal-browser"],"packages":["google-chrome","stow"],"sessionVariables":["FLEET_PROFILE"]}}'
PI_DAEMONS=(pi-stt-worker pi-telegram pi-whatsapp whatsapp-bridge vault-auto-sync)
# Every workstation gets its own OpenBao access file through sops-nix, so the
# devbox may carry sops-nix's unit (WantedBy default.target) and that one secret;
# nothing else of the control plane.
DEVBOX_HOST_UNITS='["sops-nix.service"]'
DEVBOX_HOST_SECRETS='["openbao-approle.json"]'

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

# --- pi mode ------------------------------------------------------------------
# Per output: the Pi package option and every Pi in home.packages, any
# home.file entry or dotLink at settings.json/models.json, and the activation
# that materializes them.
PI_APPLY="hcs: let
  $GET_NAME
  inherit (builtins) attrNames mapAttrs filter elem match toString;
  isSettings = n: match \"\\\\.pi/agent/(settings|models)\\\\.json\" n != null;
  one = hc: let c = hc.config; pkg = c.fleet.pi.package; act = c.home.activation.piAgentSettings or null; in {
    system = hc.pkgs.stdenv.hostPlatform.system;
    keyed = c.fleet.pi.openGatewayKvPath != \"\" || c.fleet.pi.localEnvFile != \"\";
    option = { drv = pkg.drvPath; name = getName pkg; version = pkg.version or null; src = toString (pkg.src or \"\"); };
    piPackages = map (p: { name = getName p; drv = p.drvPath or null; })
      (filter (p: elem (getName p) [ \"pi\" \"pi-coding-agent\" ]) c.home.packages);
    files = filter isSettings (filter (n: c.home.file.\${n}.enable) (attrNames c.home.file));
    links = filter isSettings (attrNames c.fleet.links);
    activation = if act == null then null else act.data;
  };
in mapAttrs (_: one) hcs"
PI_PACKAGES_APPLY='ps: builtins.mapAttrs (_: s: { drv = s.pi.drvPath; name = s.pi.pname; version = s.pi.version; src = toString s.pi.src; }) ps'

# --- links mode ---------------------------------------------------------------
# The checkout each live host must link into. Pinned here, not read from the
# host modules: the check is that the modules still say this (the vault's
# 6_missions/dotfiles/repository.md for the macbook and the homelab).
declare -A LIVE_CHECKOUT=(
  [macbook]=/Users/aviral/dotfiles
  [devbox]=/home/aviral/dotfiles
  [homelab]=/home/avirus/dotfiles
)
PINNED_OUTPUTS=(fleet)
LINUX_OUTPUTS=(devbox homelab fleet)
MAC_ONLY_LINKS='[".config/ghostty/config",".aerospace.toml"]'
REX_LINK_PREFIX=.config/rex/
# Linked on live outputs only (L3's one exception, L6).
LIVE_ONLY_LINKS='[".config/git/ssh-rewrite"]'
GIT_CONFIG_LINK=.config/git/config
GIT_REWRITE_LINK=.config/git/ssh-rewrite
GIT_CONFIG_SRC=git/.config/git/config
GIT_REWRITE_SRC=git/.config/git/ssh-rewrite
WEB_FETCH=.pi/agent/extensions/web-fetch
TERMINAL_BROWSER=.agents/skills/terminal-browser

# Per output: its link mode and checkout, every dotLink with the target it
# leads to and what its home.file source is, every enabled home.file target,
# and the web-fetch build the pinned links use.
LINKS_APPLY="hcs: let
  inherit (builtins) attrNames mapAttrs isAttrs toString filter;
  wf = \"$WEB_FETCH\";
  one = hc: let c = hc.config; f = c.home.file; in {
    system = hc.pkgs.stdenv.hostPlatform.system;
    mode = c.fleet.dotfiles.mode;
    checkout = c.fleet.dotfiles.checkout;
    links = mapAttrs (t: l: let s = f.\${t}.source; in {
      inherit (l) target mode path;
      enabled = f.\${t}.enable;
      # An out-of-store symlink is a derivation whose whole build is one ln -s.
      linkCommand = if isAttrs s then (s.buildCommand or null) else null;
      source = toString s;
    }) c.fleet.links;
    homeFiles = filter (n: f.\${n}.enable) (attrNames f);
    webFetch = {
      out = toString c.fleet.pi.webFetch;
      drv = c.fleet.pi.webFetch.drvPath;
      nodeModules = if f ? \"\${wf}/node_modules\" then toString f.\"\${wf}/node_modules\".source else null;
    };
  };
in mapAttrs (_: one) hcs"

# --- browser mode -------------------------------------------------------------
# The Mac's browser: the Google Chrome cask's app binary (Brewfile), pinned
# here, not read from the module: the check is that the module still says this.
MAC_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
# A package name that is a browser.
BROWSER_RE='^((ungoogled-)?chromium(-.*)?|google-chrome(-.*)?|chrome)$'

# One output: CHROME_PATH, the output's own pkgs.chromium (Linux), the
# chromium packages it installs, the playwright-mcp wrapper and the activation
# that writes the MCP configs. Each output and each core system is evaluated
# on its own, so one that fails to evaluate is named and the rest still report.
BROWSER_APPLY="hc: let
  $GET_NAME
  inherit (builtins) map filter toString;
  c = hc.config; p = hc.pkgs; linux = p.stdenv.hostPlatform.isLinux;
  named = n: filter (x: getName x == n) c.home.packages;
  act = c.home.activation.agentMcpServers or null;
in {
  system = p.stdenv.hostPlatform.system;
  inherit linux;
  chromePath = if c.home.sessionVariables ? CHROME_PATH then toString c.home.sessionVariables.CHROME_PATH else null;
  chromium = if linux then { out = p.chromium.outPath; version = p.chromium.version; } else null;
  chromiumOuts = map (x: x.outPath) (named \"chromium\");
  packages = map getName c.home.packages;
  playwright = map (x: x.drvPath) (named \"playwright-mcp\");
  activation = if act == null then null else act.data;
}"
BROWSER_CORE_APPLY="hc: let
  $GET_NAME
in {
  packages = map getName hc.config.home.packages;
  chromePath = hc.config.home.sessionVariables.CHROME_PATH or null;
}"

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
  nix_eval "$tmp/homelab-links.json" homeConfigurations.homelab "hc: builtins.attrNames hc.config.fleet.links" &
  homelab_links_pid=$!
  nix_eval "$tmp/stacks.json" fleet.layers "$STACK_APPLY" &
  stacks_pid=$!
fi

if [ "$RUN_PI" = 1 ]; then
  nix_eval "$tmp/pi.json" homeConfigurations "$PI_APPLY" &
  pi_pid=$!
  nix_eval "$tmp/pi-packages.json" packages "$PI_PACKAGES_APPLY" &
  pi_packages_pid=$!
fi

if [ "$RUN_LINKS" = 1 ]; then
  nix_eval "$tmp/links.json" homeConfigurations "$LINKS_APPLY" &
  links_pid=$!
fi

if [ "$RUN_BROWSER" = 1 ]; then
  mapfile -t browser_outputs < <("$NIX" --extra-experimental-features "nix-command flakes" eval --json \
    --no-write-lock-file "${REX_ARGS[@]}" "$REPO#homeConfigurations" --apply builtins.attrNames 2>/dev/null | jq -r '.[]')
  mapfile -t browser_systems < <("$NIX" --extra-experimental-features "nix-command flakes" eval --json \
    --no-write-lock-file "${REX_ARGS[@]}" "$REPO#fleet.layers.core" --apply builtins.attrNames 2>/dev/null | jq -r '.[]')
  declare -A browser_pid=() browser_core_pid=()
  for o in "${browser_outputs[@]}"; do
    nix_eval "$tmp/browser.$o.json" "homeConfigurations.\"$o\"" "$BROWSER_APPLY" &
    browser_pid[$o]=$!
  done
  for sys in "${browser_systems[@]}"; do
    nix_eval "$tmp/browser-core.$sys.json" "fleet.layers.core.$sys" "$BROWSER_CORE_APPLY" &
    browser_core_pid[$sys]=$!
  done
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
  if ! wait "$homelab_links_pid"; then
    fail "layers: homeConfigurations.homelab.config.fleet.links does not evaluate: $(nix_error "$tmp/homelab-links.json")"
    layers_ok=0
  fi
fi

if [ "$RUN_LAYERS" = 1 ] && [ "$layers_ok" = 1 ]; then
  D="$tmp/dump.json"
  ST="$tmp/stacks.json"

  # --- (1) homelab = its baseline + the pinned delta + its dotLinks -----------
  # The pin, completed with the dotLinks the baseline lacks (sorted, as
  # approved-deltas.json stores lists).
  HOMELAB_DELTA="$(jq -cn --slurpfile base "$HOMELAB_BASELINE" --slurpfile links "$tmp/homelab-links.json" --argjson d "$HOMELAB_DELTA" '
    $d | .add.homeFiles = (($links[0] - $base[0].homeFiles) | sort)')"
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
    fail "(1) homelab differs from $HOMELAB_BASELINE + the S02 additions, the S04 rename, the S05 stow removal, the S06 browser and the dotLinks ($(wc -l <"$tmp/homelab.diff") line(s)):"
    sed 's/^/       /' "$tmp/homelab.diff" | head -20
  else
    pass "(1) homelab dump = $HOMELAB_BASELINE + the S02 additions, the S04 rename, the S05 stow removal, the S06 browser and its $(jq '.add.homeFiles | length' <<<"$HOMELAB_DELTA") new dotLinks, nothing else"
  fi
  approved="$(jq -c '.outputs.homelab // null' tests/nix-baseline/approved-deltas.json)"
  if jq -en --argjson a "$approved" --argjson b "$HOMELAB_DELTA" '$a == $b' >/dev/null; then
    pass "(1) approved-deltas.json approves exactly that for homelab and nothing more"
  else
    fail "(1) approved-deltas.json outputs.homelab differs from the pinned delta: $(jq -cn --argjson a "$approved" --argjson b "$HOMELAB_DELTA" '
      def files(x): x.add.homeFiles // [];
      {approved_only: (files($a) - files($b)), expected_only: (files($b) - files($a)),
       rest_equal: (($a | del(.add.homeFiles)) == ($b | del(.add.homeFiles)))}')"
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
  got="$(jq -r --slurpfile st "$ST" --argjson own "$DEVBOX_HOST_UNITS" '
    (($st[0].controlPlane.units | keys) - ($st[0].workstation.units | keys) - $own) as $cp
    | .devbox.systemdUserUnits | keys | map(select(. as $u | $cp | index($u))) | join(", ")' "$D")"
  cp_units="$(jq -r '(.controlPlane.units | keys) - (.workstation.units | keys) | length' "$ST")"
  if [ -z "$got" ]; then pass "(3) devbox: none of the $cp_units units the control-plane layer declares"; else fail "(3) devbox: declares control-plane unit(s): $got"; fi
  got="$(jq -r --slurpfile st "$ST" --argjson own "$DEVBOX_HOST_SECRETS" '
    ($st[0].controlPlane.secrets - $st[0].workstation.secrets - $own) as $cp
    | .devbox.sopsSecrets | keys | map(select(. as $s | $cp | index($s))) | join(", ")' "$D")"
  cp_secrets="$(jq -r '.controlPlane.secrets - .workstation.secrets | length' "$ST")"
  if [ -z "$got" ]; then pass "(3) devbox: none of the $cp_secrets sops secrets the control-plane layer declares"; else fail "(3) devbox: declares control-plane sops secret(s): $got"; fi
  got="$(jq -r --argjson own "$DEVBOX_HOST_UNITS" '.devbox.systemdUserUnits | to_entries | map(select(.value | length > 0) | select(.key as $k | $own | index($k) | not) | "\(.key) (WantedBy \(.value | join(" ")))") | join(", ")' "$D")"
  if [ -z "$got" ]; then pass "(3) devbox: no user unit has a WantedBy (beyond its own sops-nix)"; else fail "(3) devbox: user unit(s) with a WantedBy: $got"; fi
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

if [ "$RUN_PI" = 1 ]; then
  pi_ok=1
  if ! wait "$pi_pid"; then
    fail "pi: homeConfigurations does not evaluate: $(nix_error "$tmp/pi.json")"
    pi_ok=0
  fi
  if ! wait "$pi_packages_pid"; then
    fail "pi: packages.<system>.pi does not evaluate: $(nix_error "$tmp/pi-packages.json")"
    pi_ok=0
  fi
fi

if [ "$RUN_PI" = 1 ] && [ "$pi_ok" = 1 ]; then
  P="$tmp/pi.json"
  PP="$tmp/pi-packages.json"
  settings_hash="$(sha256sum pi/.pi/agent/settings.json | cut -d' ' -f1)"
  models_hash="$(sha256sum pi/.pi/agent/models.json | cut -d' ' -f1)"
  for o in $(jq -r 'keys[]' "$P"); do
    # --- (P1) one Pi, the option's ------------------------------------------
    got="$(jq -r --arg o "$o" '.[$o] | .option.drv as $d | .piPackages
      | if length == 1 and .[0].drv == $d then "" else map("\(.name) \(.drv)") | join(", ") end' "$P")"
    if [ -z "$got" ]; then pass "(P1) $o: one Pi in home.packages, fleet.pi.package"; else fail "(P1) $o: Pi packages are [$got], expected only fleet.pi.package ($(jq -r --arg o "$o" '.[$o].option.drv' "$P"))"; fi

    # --- (P2) it is nix/packages/pi -----------------------------------------
    got="$(jq -rn --slurpfile p "$P" --slurpfile pp "$PP" --arg o "$o" '
      $p[0][$o] as $x | $pp[0][$x.system] as $f
      | [ (if ($x.option.src | endswith("-source/nix/packages/pi")) then empty else "src \($x.option.src) is not the flake'"'"'s nix/packages/pi" end),
          (if $x.option.src == $f.src then empty else "src differs from packages.\($x.system).pi (\($f.src))" end),
          (if $x.option.name == $f.name and $x.option.version == $f.version then empty else "\($x.option.name) \($x.option.version) != packages.\($x.system).pi \($f.name) \($f.version)" end),
          (if $x.keyed or $x.option.drv == $f.drv then empty else "drvPath \($x.option.drv) != packages.\($x.system).pi \($f.drv)" end) ]
      | join("; ")')"
    how="$(jq -r --arg o "$o" 'if .[$o].keyed then "the keyed build of" else "exactly" end' "$P")"
    if [ -z "$got" ]; then pass "(P2) $o: Pi is $how nix/packages/pi ($(jq -r --arg o "$o" '.[$o].option | "\(.name) \(.version)"' "$P"))"; else fail "(P2) $o: $got"; fi

    # --- (P3) settings.json and models.json are activation copies -----------
    got="$(jq -r --arg o "$o" '.[$o] | (.files + .links) | unique | join(", ")' "$P")"
    if [ -z "$got" ]; then pass "(P3) $o: settings.json and models.json are not links"; else fail "(P3) $o: linked, not copied: $got"; fi
    act="$(jq -r --arg o "$o" '.[$o].activation // ""' "$P")"
    for f in "settings.json 0600 $settings_hash" "models.json 0644 $models_hash"; do
      set -- $f
      n="${1//./\\.}"
      if grep -qE "^ *sync_pi_file /nix/store/[a-z0-9]{32}-$n \"\\\$HOME/\\.pi/agent/$n\" $2 $3\$" <<<"$act" &&
        grep -q 'run install -m "\$3" "\$1" "\$2"' <<<"$act"; then
        pass "(P3) $o: $1 is an activation copy (install -m $2 from its store base, stamp = sha256 of the tracked file)"
      else
        fail "(P3) $o: no activation copy of $1 with the base-hash stamp $3"
      fi
    done
  done
fi

if [ "$RUN_LINKS" = 1 ]; then
  links_ok=1
  if ! wait "$links_pid"; then
    fail "links: homeConfigurations does not evaluate: $(nix_error "$tmp/links.json")"
    links_ok=0
  fi
fi

if [ "$RUN_LINKS" = 1 ] && [ "$links_ok" = 1 ]; then
  K="$tmp/links.json"

  # --- (L1) live hosts link into their checkout ------------------------------
  for o in "${!LIVE_CHECKOUT[@]}"; do
    want="${LIVE_CHECKOUT[$o]}"
    if ! jq -e --arg o "$o" 'has($o)' "$K" >/dev/null; then fail "(L1) $o: no such output"; continue; fi
    got="$(jq -r --arg o "$o" '.[$o] | "\(.mode) \(.checkout)"' "$K")"
    if [ "$got" = "live $want" ]; then pass "(L1) $o: live, checkout $want"; else fail "(L1) $o: mode/checkout is '$got', expected 'live $want'"; fi
    bad="$(jq -r --arg o "$o" --arg c "$want/" '.[$o].links | to_entries
      | map(select((.value.target | startswith($c) | not) or (.value.target | startswith("/nix/store")) or .value.mode != "live"))
      | map("\(.key) -> \(.value.target)") | .[:5] | join(", ")' "$K")"
    n="$(jq -r --arg o "$o" '.[$o].links | length' "$K")"
    if [ "$n" -eq 0 ]; then fail "(L1) $o: links nothing"
    elif [ -z "$bad" ]; then pass "(L1) $o: all $n links lead into $want, none into /nix/store"
    else fail "(L1) $o: link(s) outside $want: $bad"; fi
    bad="$(jq -r --arg o "$o" '.[$o].links | to_entries
      | map(select(.value.linkCommand != ("ln -s " + (.value.target | if test("^[a-zA-Z0-9,._+:@%/-]+$") then . else "'"'"'" + . + "'"'"'" end) + " $out")))
      | map("\(.key) (source \(.value.source))") | .[:5] | join(", ")' "$K")"
    if [ -z "$bad" ]; then pass "(L1) $o: every home.file source is an out-of-store symlink to its target"
    else fail "(L1) $o: home.file source is not mkOutOfStoreSymlink of the target: $bad"; fi
  done

  # --- (L2) pinned hosts link into the store ----------------------------------
  for o in "${PINNED_OUTPUTS[@]}"; do
    if ! jq -e --arg o "$o" 'has($o)' "$K" >/dev/null; then fail "(L2) $o: no such output"; continue; fi
    got="$(jq -r --arg o "$o" '.[$o] | "\(.mode) \(.checkout)"' "$K")"
    if [ "$got" = "pinned null" ]; then pass "(L2) $o: pinned, no checkout"; else fail "(L2) $o: mode/checkout is '$got', expected 'pinned null'"; fi
    bad="$(jq -r --arg o "$o" '.[$o].links | to_entries
      | map(select((.value.target | test("^/nix/store/[a-z0-9]{32}-") | not) or .value.mode != "pinned"
                   or .value.linkCommand != null or .value.source != .value.target))
      | map("\(.key) -> \(.value.target) (source \(.value.source)\(if .value.linkCommand then ", built by: \(.value.linkCommand)" else "" end))") | .[:5] | join(", ")' "$K")"
    n="$(jq -r --arg o "$o" '.[$o].links | length' "$K")"
    if [ "$n" -eq 0 ]; then fail "(L2) $o: links nothing"
    elif [ -z "$bad" ]; then pass "(L2) $o: all $n links are store paths (home.file source = the store copy, no out-of-store symlink)"
    else fail "(L2) $o: link(s) not a store copy: $bad"; fi
  done

  # --- (L3) one Linux set; the Mac's is it plus its two, minus Rex -----------
  # The one exception: a pinned output (fleet) lacks the live-only links.
  ref="${LINUX_OUTPUTS[0]}"
  for o in "${LINUX_OUTPUTS[@]:1}"; do
    pinned=false
    [[ " ${PINNED_OUTPUTS[*]} " == *" $o "* ]] && pinned=true
    got="$(jq -r --arg a "$ref" --arg b "$o" --argjson pinned "$pinned" --argjson live "$LIVE_ONLY_LINKS" '
      (.[$a].links | keys | if $pinned then . - $live else . end) as $x | (.[$b].links | keys) as $y
      | (($y - $x) | map("+ \(.)")) + (($x - $y) | map("- \(.)")) | .[:8] | join(", ")' "$K")"
    n="$(jq -r --arg o "$o" '.[$o].links | length' "$K")"
    if [ -z "$got" ] && [ "$pinned" = true ]; then pass "(L3) $o links $ref's targets minus exactly the live-only $(jq -r 'join(", ")' <<<"$LIVE_ONLY_LINKS") ($n targets)"
    elif [ -z "$got" ]; then pass "(L3) $o links the same $n targets as $ref"
    else fail "(L3) $o vs $ref$([ "$pinned" = true ] && echo " minus the live-only links"): $got"; fi
  done
  got="$(jq -r --arg a "$ref" --argjson live "$LIVE_ONLY_LINKS" '$live - (.[$a].links | keys) | join(", ")' "$K")"
  if [ -z "$got" ]; then pass "(L3) $ref links every live-only target ($(jq -r 'join(", ")' <<<"$LIVE_ONLY_LINKS"))"
  else fail "(L3) $ref lacks live-only target(s): $got"; fi
  rex_n="$(jq -r --arg o "$ref" --arg p "$REX_LINK_PREFIX" '.[$o].links | keys | map(select(startswith($p))) | length' "$K")"
  if [ "$rex_n" -eq 0 ]; then
    fail "(L3) $ref links no Rex config ($REX_LINK_PREFIX*): nothing to measure"
  else
    got="$(jq -r --arg a "$ref" --arg p "$REX_LINK_PREFIX" --argjson mac "$MAC_ONLY_LINKS" '
      ((.[$a].links | keys | map(select(startswith($p) | not))) + $mac | unique) as $want | (.macbook.links | keys) as $got
      | (($got - $want) | map("+ \(.)")) + (($want - $got) | map("- \(.)")) | .[:8] | join(", ")' "$K")"
    if [ -z "$got" ]; then pass "(L3) macbook links $ref's set + ghostty and aerospace - the $rex_n Rex configs"
    else fail "(L3) macbook vs $ref's set + ghostty/aerospace - Rex: $got"; fi
  fi

  # --- (L4) web-fetch resolves its node_modules in pinned mode ---------------
  for o in "${PINNED_OUTPUTS[@]}"; do
    got="$(jq -r --arg o "$o" --arg w "$WEB_FETCH/" '.[$o] as $x | $x.webFetch.out as $out
      | ($x.links | to_entries | map(select(.key | startswith($w)))) as $files
      | [ (if ($out | test("^/nix/store/[a-z0-9]{32}-pi-web-fetch")) then empty else "web-fetch build \($out) is not a store path" end),
          (if ($x.webFetch.drv | test("^/nix/store/[a-z0-9]{32}-.*\\.drv$")) then empty else "no drvPath" end),
          (if ($files | length) > 0 then empty else "no web-fetch file is linked" end),
          (if ($files | any(.key == ($w + "index.ts"))) then empty else "index.ts is not linked" end),
          ($files[] | select(.value.target != ($out + "/" + (.key | ltrimstr($w)))) | "\(.key) -> \(.value.target) is not in \($out)"),
          (if $x.webFetch.nodeModules == ($out + "/node_modules") then empty else "node_modules is \($x.webFetch.nodeModules), expected \($out)/node_modules" end),
          (if ($x.homeFiles | index($w + "node_modules")) != null then empty else "no home.file \($w)node_modules" end) ]
      | join("; ")' "$K")"
    if [ -z "$got" ]; then
      pass "(L4) $o: $WEB_FETCH/{index.ts,…} and node_modules are siblings in $(jq -r --arg o "$o" '.[$o].webFetch.out' "$K") (drv $(jq -r --arg o "$o" '.[$o].webFetch.drv | sub("^/nix/store/"; "") | .[0:12]' "$K")…)"
    else
      fail "(L4) $o: $got"
    fi
  done

  # --- (L5) terminal-browser is never linked ----------------------------------
  got="$(jq -r --arg t "$TERMINAL_BROWSER" 'to_entries | map(.key as $o | (.value.homeFiles + (.value.links | keys))
    | map(select(. == $t or startswith($t + "/"))) | unique | map("\($o): \(.)")) | add | join(", ")' "$K")"
  if [ -z "$got" ]; then pass "(L5) $TERMINAL_BROWSER is linked on no output"; else fail "(L5) $TERMINAL_BROWSER linked: $got"; fi

  # --- (L6) the GitHub SSH rewrite reaches live hosts only ---------------------
  if ! command -v git >/dev/null 2>&1; then
    fail "(L6) git is not on PATH"
  else
    gitc() { git config -f "$REPO/$GIT_CONFIG_SRC" --no-includes "$@"; }
    name="$(gitc --get user.name)"
    if [ -n "$name" ]; then pass "(L6) $GIT_CONFIG_SRC sets user.name ($name)"; else fail "(L6) $GIT_CONFIG_SRC sets no user.name"; fi
    got="$(gitc --get-regexp '^url\..*\.insteadof$')"
    if [ -z "$got" ]; then pass "(L6) $GIT_CONFIG_SRC carries no insteadOf"; else fail "(L6) $GIT_CONFIG_SRC carries insteadOf: $got"; fi
    if gitc --get-all include.path | grep -qx ssh-rewrite; then pass "(L6) $GIT_CONFIG_SRC includes ssh-rewrite by a relative path"; else fail "(L6) $GIT_CONFIG_SRC has no include.path = ssh-rewrite"; fi
    rewrite="$(git config -f "$REPO/$GIT_REWRITE_SRC" --get-regexp '^url\..*\.insteadof$')"
    if [ "$rewrite" = "url.git@github.com:.insteadof https://github.com/" ]; then pass "(L6) $GIT_REWRITE_SRC rewrites https://github.com/ to git@github.com:"
    else fail "(L6) $GIT_REWRITE_SRC: '$rewrite', expected url.git@github.com:.insteadof https://github.com/"; fi
    for o in $(jq -r 'keys[]' "$K"); do
      mode="$(jq -r --arg o "$o" '.[$o].mode' "$K")"
      has() { jq -e --arg o "$o" --arg t "$1" '.[$o].links | has($t)' "$K" >/dev/null; }
      has "$GIT_CONFIG_LINK" || { fail "(L6) $o: does not link $GIT_CONFIG_LINK"; continue; }
      if [ "$mode" = live ]; then
        if has "$GIT_REWRITE_LINK"; then pass "(L6) $o (live): links $GIT_CONFIG_LINK and $GIT_REWRITE_LINK"; else fail "(L6) $o (live): does not link $GIT_REWRITE_LINK"; fi
      else
        if has "$GIT_REWRITE_LINK"; then fail "(L6) $o ($mode): links $GIT_REWRITE_LINK"; else pass "(L6) $o ($mode): links $GIT_CONFIG_LINK, not $GIT_REWRITE_LINK"; fi
      fi
      # The output's .config/git as git sees it: every link it makes there,
      # leading to the store file (pinned) or the tracked file (live).
      H="$tmp/git-home.$o"
      mkdir -p "$H/.config/git"
      missing=""
      while IFS=$'\t' read -r t src; do
        [ -e "$src" ] || { missing="$missing $src"; continue; }
        ln -s "$src" "$H/$t"
      done < <(jq -r --arg o "$o" --arg r "$REPO" '.[$o].links | to_entries[] | select(.key | startswith(".config/git/"))
        | [.key, (if .value.mode == "live" then $r + "/" + .value.path else .value.target end)] | @tsv' "$K")
      [ -z "$missing" ] || { fail "(L6) $o: link target(s) not on disk:$missing"; continue; }
      g() { env -i HOME="$H" XDG_CONFIG_HOME="$H/.config" GIT_CONFIG_NOSYSTEM=1 PATH="$PATH" git "$@" 2>"$tmp/git-err.$o"; }
      got_name="$(g config --get user.name)"
      url="$(g ls-remote --get-url https://github.com/o/r)"
      err="$(cat "$tmp/git-err.$o")"
      if [ "$mode" = live ]; then want=git@github.com:o/r; else want=https://github.com/o/r; fi
      if [ "$got_name" = "$name" ] && [ "$url" = "$want" ] && [ -z "$err" ]; then
        pass "(L6) $o: git reads user.name, https://github.com/o/r -> $url"
      else
        fail "(L6) $o: user.name '$got_name', https://github.com/o/r -> '$url' (expected $want)${err:+, stderr: $err}"
      fi
    done
  fi
fi

if [ "$RUN_BROWSER" = 1 ]; then
  # Fold what evaluated into one object per kind; name what did not.
  [ "${#browser_outputs[@]}" -gt 0 ] || fail "browser: homeConfigurations lists no output (or does not evaluate)"
  [ "${#browser_systems[@]}" -gt 0 ] || fail "browser: fleet.layers.core lists no system (or does not evaluate)"
  echo '{}' >"$tmp/browser.json"
  for o in "${browser_outputs[@]}"; do
    if wait "${browser_pid[$o]}"; then
      jq --arg o "$o" --slurpfile v "$tmp/browser.$o.json" '.[$o] = $v[0]' "$tmp/browser.json" >"$tmp/browser.json.new" && mv "$tmp/browser.json.new" "$tmp/browser.json"
    else
      fail "browser: $o does not evaluate: $(nix_error "$tmp/browser.$o.json")"
    fi
  done
  echo '{}' >"$tmp/browser-core.json"
  for sys in "${browser_systems[@]}"; do
    if wait "${browser_core_pid[$sys]}"; then
      jq --arg s "$sys" --slurpfile v "$tmp/browser-core.$sys.json" '.[$s] = $v[0]' "$tmp/browser-core.json" >"$tmp/browser-core.json.new" && mv "$tmp/browser-core.json.new" "$tmp/browser-core.json"
    else
      fail "(B2) core/$sys: the core layer does not evaluate: $(nix_error "$tmp/browser-core.$sys.json")"
    fi
  done

  B="$tmp/browser.json"
  BC="$tmp/browser-core.json"

  # --- (B1) Linux: CHROME_PATH is the output's own nixpkgs chromium ------------
  n_linux=0
  for o in $(jq -r 'to_entries[] | select(.value.linux) | .key' "$B"); do
    n_linux=$((n_linux + 1))
    got="$(jq -r --arg o "$o" '.[$o] as $x | ($x.chromium.out + "/bin/chromium") as $want
      | [ (if $x.chromePath == null then "CHROME_PATH is not set"
           elif ($x.chromePath | test("^/nix/store/[a-z0-9]{32}-chromium-[^/]+/bin/chromium$") | not) then "CHROME_PATH \($x.chromePath) is not a /nix/store/<hash>-chromium-<version>/bin/chromium path"
           elif $x.chromePath != $want then "CHROME_PATH \($x.chromePath) is not this output'"'"'s pkgs.chromium (\($want))"
           else empty end),
          (if ($x.chromiumOuts | index($x.chromium.out)) != null then empty else "pkgs.chromium (\($x.chromium.out)) is not in home.packages" end)
        ] | join("; ")' "$B")"
    if [ -z "$got" ]; then pass "(B1) $o: CHROME_PATH = $(jq -r --arg o "$o" '.[$o].chromePath' "$B") (chromium $(jq -r --arg o "$o" '.[$o].chromium.version' "$B"), installed)"
    else fail "(B1) $o: $got"; fi
    got="$(jq -r --arg o "$o" '.[$o].packages | map(select(test("^google-chrome"))) | unique | join(", ")' "$B")"
    if [ -z "$got" ]; then pass "(B1) $o: no google-chrome"; else fail "(B1) $o: carries $got"; fi
  done
  [ "$n_linux" -gt 0 ] || fail "(B1) no Linux output: nothing to measure"

  # --- (B2) core carries no browser --------------------------------------------
  for sys in $(jq -r 'keys[]' "$BC"); do
    got="$(jq -r --arg s "$sys" --arg re "$BROWSER_RE" '.[$s].packages | map(select(test($re))) | unique | join(", ")' "$BC")"
    n="$(jq -r --arg s "$sys" '.[$s].packages | unique | length' "$BC")"
    if [ -z "$got" ]; then pass "(B2) core/$sys: no browser among its $n packages"; else fail "(B2) core/$sys: carries a browser: $got"; fi
    got="$(jq -r --arg s "$sys" '.[$s].chromePath // empty' "$BC")"
    if [ -z "$got" ]; then pass "(B2) core/$sys: sets no CHROME_PATH"; else fail "(B2) core/$sys: sets CHROME_PATH=$got"; fi
  done

  # --- (B3) the Mac: Chrome from the Homebrew cask -----------------------------
  if ! jq -e 'has("macbook")' "$B" >/dev/null; then
    fail "(B3) no macbook output (or it did not evaluate)"
  else
    got="$(jq -r '.macbook.chromePath // "unset"' "$B")"
    if [ "$got" = "$MAC_CHROME" ]; then pass "(B3) macbook: CHROME_PATH = $MAC_CHROME"; else fail "(B3) macbook: CHROME_PATH is '$got', expected '$MAC_CHROME'"; fi
    got="$(jq -r --arg re "$BROWSER_RE" '.macbook.packages | map(select(test($re))) | unique | join(", ")' "$B")"
    if [ -z "$got" ]; then pass "(B3) macbook: no browser from Nix"; else fail "(B3) macbook: installs $got from Nix (Chrome is the Homebrew cask)"; fi
    if grep -qx 'cask "google-chrome"' "$REPO/Brewfile"; then pass "(B3) Brewfile keeps cask \"google-chrome\""; else fail "(B3) Brewfile has no cask \"google-chrome\""; fi
  fi

  # --- (B4) the Playwright MCP wrapper and the agents' configs -----------------
  if grep -q -- '--executable-path "\$chrome"' "$REPO/scripts/playwright-mcp" && grep -q 'chrome="\${CHROME_PATH:-}"' "$REPO/scripts/playwright-mcp"; then
    pass "(B4) scripts/playwright-mcp passes --executable-path \"\$CHROME_PATH\""
  else
    fail "(B4) scripts/playwright-mcp does not pass --executable-path from CHROME_PATH"
  fi
  got="$(jq -r '.mcpServers.playwright.command // empty' "$REPO/agent-mcp/claude.json")"
  if [ "$got" = playwright-mcp ]; then pass "(B4) agent-mcp/claude.json: playwright runs playwright-mcp"; else fail "(B4) agent-mcp/claude.json: playwright command is '$got'"; fi
  if awk '/^\[mcp_servers\.playwright\]/ { t = 1; next } /^\[/ { t = 0 } t && $0 == "command = \"playwright-mcp\"" { ok = 1 } END { exit !ok }' "$REPO/agent-mcp/codex.toml"; then
    pass "(B4) agent-mcp/codex.toml: [mcp_servers.playwright] runs playwright-mcp"
  else
    fail "(B4) agent-mcp/codex.toml: [mcp_servers.playwright] does not run playwright-mcp"
  fi
  for o in $(jq -r 'keys[]' "$B"); do
    got="$(jq -r --arg o "$o" '.[$o].playwright | if length == 1 and (.[0] | test("^/nix/store/[a-z0-9]{32}-playwright-mcp\\.drv$")) then "" else "playwright-mcp packages: \(.)" end' "$B")"
    if [ -z "$got" ]; then pass "(B4) $o: installs playwright-mcp ($(jq -r --arg o "$o" '.[$o].playwright[0] | sub("^/nix/store/"; "") | .[0:12]' "$B")…)"; else fail "(B4) $o: $got"; fi
    act="$(jq -r --arg o "$o" '.[$o].activation // ""' "$B")"
    files="$(grep -oE '/nix/store/[a-z0-9]{32}-(claude\.json|codex\.toml)' <<<"$act" | sort -u)"
    bad=""
    grep -qE '^ *run /nix/store/[a-z0-9]{32}-agent-mcp-merge/bin/agent-mcp-merge /nix/store/[a-z0-9]{32}-claude\.json /nix/store/[a-z0-9]{32}-codex\.toml$' <<<"$act" || bad="no agentMcpServers activation running agent-mcp-merge on claude.json and codex.toml"
    for f in $files; do
      case "$f" in *claude.json) src=agent-mcp/claude.json ;; *) src=agent-mcp/codex.toml ;; esac
      cmp -s "$f" "$REPO/$src" || bad="${bad:+$bad; }$f is not $src"
    done
    if [ -z "$bad" ]; then pass "(B4) $o: agentMcpServers merges agent-mcp/claude.json and agent-mcp/codex.toml"; else fail "(B4) $o: $bad"; fi
  done
fi

echo "nix-layers $MODE: $PASS passed, $FAIL failed in $(($(date +%s) - started)) s"
[ "$FAIL" -eq 0 ]
