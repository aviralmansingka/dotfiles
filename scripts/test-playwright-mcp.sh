#!/usr/bin/env bash
# Paths: scripts/test-playwright-mcp.sh scripts/playwright-mcp scripts/agent-mcp-merge agent-mcp/** nix/pkgs/playwright-mcp.nix docs/ci-tests/playwright-mcp.md
#
# playwright-mcp suite (nix-common-core S06), offline: npx and uname are
# stubs, every HOME is a temp directory, nothing is fetched or launched.
#
# scripts/playwright-mcp (the wrapper Claude Code and Codex start):
#   (W1) it runs `npx -y @playwright/mcp@<pinned>` with --executable-path
#        "$CHROME_PATH" and --isolated, and passes extra arguments through;
#   (W2) --headless on Linux with neither DISPLAY nor WAYLAND_DISPLAY, not
#        with either one, not on macOS; PLAYWRIGHT_MCP_HEADLESS=1/0 forces it
#        either way, any other value is refused;
#   (W3) CHROME_PATH unset, empty or not an executable file: exit 1 with a
#        message naming CHROME_PATH, and npx is never run;
#   (W4) the pinned version is an exact x.y.z.
#
# scripts/agent-mcp-merge (the activation that writes the servers in):
#   (M1) a fresh HOME gets ~/.claude.json and ~/.codex/config.toml holding
#        agent-mcp/'s servers, both mode 0600;
#   (M2) an existing ~/.claude.json keeps every other key and server, and a
#        stale playwright entry is replaced;
#   (M3) an existing config.toml keeps every other line; the managed block is
#        replaced in place, never duplicated;
#   (M4) a second run changes nothing (byte-identical, "unchanged");
#   (M5) a ~/.claude.json that is not a JSON object, and a config.toml that
#        declares mcp_servers.playwright itself, are left byte-identical with
#        a warning, exit 0;
#   (M6) the merged config.toml parses as TOML (python3 tomllib, when there);
#   (M7) both tracked configs start `playwright-mcp`, the wrapper.
#
# Usage: scripts/test-playwright-mcp.sh   exit 0 pass, 1 fail
set -uo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
WRAPPER="$REPO/scripts/playwright-mcp"
MERGE="$REPO/scripts/agent-mcp-merge"
CLAUDE_SRC="$REPO/agent-mcp/claude.json"
CODEX_SRC="$REPO/agent-mcp/codex.toml"

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS $*"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL $*"; }

command -v jq >/dev/null 2>&1 || { echo "FAIL playwright-mcp: jq is required"; exit 1; }

tmp="$(mktemp -d "${TMPDIR:-/tmp}/playwright-mcp-test.XXXXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT

# --- stubs ---------------------------------------------------------------------
mkdir -p "$tmp/bin-linux" "$tmp/bin-darwin"
for os in linux darwin; do
  cat >"$tmp/bin-$os/npx" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$@" >"$NPX_LOG"
EOF
  name=Linux; [ "$os" = darwin ] && name=Darwin
  printf '#!/bin/sh\necho %s\n' "$name" >"$tmp/bin-$os/uname"
  chmod +x "$tmp/bin-$os/npx" "$tmp/bin-$os/uname"
done
chrome="$tmp/browser dir/chromium"
mkdir -p "$(dirname "$chrome")"
printf '#!/bin/sh\nexit 0\n' >"$chrome"
chmod +x "$chrome"
noexec="$tmp/not-exec"
: >"$noexec"

version="$(sed -nE 's/^PLAYWRIGHT_MCP_VERSION=(.*)$/\1/p' "$WRAPPER")"

# run_wrapper <os> <env...> -- <args...>: argv npx got, one per line, in $tmp/argv;
# exit code in $rc, stderr in $tmp/err.
run_wrapper() {
  local os="$1"; shift
  local envs=()
  while [ "$#" -gt 0 ] && [ "$1" != -- ]; do envs+=("$1"); shift; done
  [ "${1:-}" = -- ] && shift
  rm -f "$tmp/argv"
  env -i HOME="$tmp" PATH="$tmp/bin-$os:/usr/bin:/bin" NPX_LOG="$tmp/argv" "${envs[@]}" \
    bash "$WRAPPER" "$@" 2>"$tmp/err"
  rc=$?
}
argv() { paste -sd' ' "$tmp/argv" 2>/dev/null; }
has_headless() { grep -qx -- --headless "$tmp/argv"; }

# --- (W4) -------------------------------------------------------------------------
if [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then pass "(W4) @playwright/mcp pinned to $version"; else fail "(W4) PLAYWRIGHT_MCP_VERSION is '$version', not an exact x.y.z"; fi

# --- (W1) -------------------------------------------------------------------------
run_wrapper linux CHROME_PATH="$chrome" DISPLAY=:0 -- --port 0 --caps vision
want="-y @playwright/mcp@$version --executable-path $chrome --isolated --port 0 --caps vision"
if [ "$rc" -eq 0 ] && [ "$(argv)" = "$want" ]; then pass "(W1) npx argv: $want"; else fail "(W1) rc=$rc argv '$(argv)', expected '$want'"; fi
if [ "$(sed -n 4p "$tmp/argv")" = "$chrome" ]; then pass "(W1) a CHROME_PATH with a space stays one argument"; else fail "(W1) CHROME_PATH split: $(argv)"; fi

# --- (W2) -------------------------------------------------------------------------
headless_case() { # <label> <want: yes|no> <os> <env...>
  local label="$1" want="$2" os="$3"; shift 3
  run_wrapper "$os" CHROME_PATH="$chrome" "$@" --
  local got=no
  has_headless && got=yes
  if [ "$rc" -eq 0 ] && [ "$got" = "$want" ]; then pass "(W2) $label: headless=$got"; else fail "(W2) $label: rc=$rc headless=$got, expected $want ($(argv))"; fi
}
headless_case "Linux, no DISPLAY, no WAYLAND_DISPLAY" yes linux
headless_case "Linux, DISPLAY=:0" no linux DISPLAY=:0
headless_case "Linux, WAYLAND_DISPLAY=wayland-0" no linux WAYLAND_DISPLAY=wayland-0
headless_case "Linux, DISPLAY empty" yes linux DISPLAY=
headless_case "macOS, no DISPLAY" no darwin
headless_case "macOS, PLAYWRIGHT_MCP_HEADLESS=1" yes darwin PLAYWRIGHT_MCP_HEADLESS=1
headless_case "Linux with DISPLAY, PLAYWRIGHT_MCP_HEADLESS=1" yes linux DISPLAY=:0 PLAYWRIGHT_MCP_HEADLESS=1
headless_case "Linux without a display, PLAYWRIGHT_MCP_HEADLESS=0" no linux PLAYWRIGHT_MCP_HEADLESS=0
run_wrapper linux CHROME_PATH="$chrome" PLAYWRIGHT_MCP_HEADLESS=yes --
if [ "$rc" -eq 1 ] && [ ! -e "$tmp/argv" ] && grep -q PLAYWRIGHT_MCP_HEADLESS "$tmp/err"; then pass "(W2) PLAYWRIGHT_MCP_HEADLESS=yes is refused"; else fail "(W2) PLAYWRIGHT_MCP_HEADLESS=yes: rc=$rc argv '$(argv)'"; fi

# --- (W3) -------------------------------------------------------------------------
for c in "unset" "empty" "missing" "not executable" "a directory"; do
  case "$c" in
    unset) run_wrapper linux DISPLAY=:0 -- ;;
    empty) run_wrapper linux CHROME_PATH= DISPLAY=:0 -- ;;
    missing) run_wrapper linux CHROME_PATH="$tmp/nope" DISPLAY=:0 -- ;;
    "not executable") run_wrapper linux CHROME_PATH="$noexec" DISPLAY=:0 -- ;;
    "a directory") run_wrapper linux CHROME_PATH="$tmp" DISPLAY=:0 -- ;;
  esac
  if [ "$rc" -eq 1 ] && [ ! -e "$tmp/argv" ] && grep -q CHROME_PATH "$tmp/err"; then
    pass "(W3) CHROME_PATH $c: exit 1, npx not run ($(head -c 70 "$tmp/err")…)"
  else
    fail "(W3) CHROME_PATH $c: rc=$rc, npx argv '$(argv)', stderr '$(cat "$tmp/err")'"
  fi
done

# --- (M7) -------------------------------------------------------------------------
got="$(jq -r '.mcpServers.playwright | "\(.type) \(.command)"' "$CLAUDE_SRC")"
if [ "$got" = "stdio playwright-mcp" ]; then pass "(M7) agent-mcp/claude.json: playwright is stdio 'playwright-mcp'"; else fail "(M7) agent-mcp/claude.json playwright: $got"; fi
if grep -qx '\[mcp_servers.playwright\]' "$CODEX_SRC" && grep -qx 'command = "playwright-mcp"' "$CODEX_SRC"; then
  pass "(M7) agent-mcp/codex.toml: [mcp_servers.playwright] command = \"playwright-mcp\""
else
  fail "(M7) agent-mcp/codex.toml lacks [mcp_servers.playwright] command = \"playwright-mcp\""
fi

# --- merge --------------------------------------------------------------------------
merge() { # <home>: run the merge there; stdout+stderr in $tmp/merge.out, exit in $rc
  env -i HOME="$1" PATH="$PATH" bash "$MERGE" "$CLAUDE_SRC" "$CODEX_SRC" >"$tmp/merge.out" 2>&1
  rc=$?
}
mode() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1"; }
toml_ok() { # <file>: 0 parses (or no tomllib), 1 not
  command -v python3 >/dev/null 2>&1 || return 0
  python3 -c 'import sys
try:
    import tomllib
except ImportError:
    sys.exit(0)
tomllib.load(open(sys.argv[1], "rb"))' "$1"
}

# (M1) fresh HOME
H="$tmp/home-fresh"; mkdir -p "$H"
merge "$H"
c="$H/.claude.json"; x="$H/.codex/config.toml"
if [ "$rc" -eq 0 ] && jq -e --slurpfile s "$CLAUDE_SRC" '.mcpServers == $s[0].mcpServers and (keys == ["mcpServers"])' "$c" >/dev/null 2>&1; then
  pass "(M1) fresh HOME: ~/.claude.json holds exactly agent-mcp's servers"
else
  fail "(M1) fresh HOME: rc=$rc ~/.claude.json: $(cat "$c" 2>/dev/null) $(cat "$tmp/merge.out")"
fi
if [ -f "$x" ] && grep -qxF "[mcp_servers.playwright]" "$x" && [ "$(grep -c '^# BEGIN dotfiles agent-mcp' "$x")" = 1 ]; then
  pass "(M1) fresh HOME: ~/.codex/config.toml holds the managed block"
else
  fail "(M1) fresh HOME: config.toml: $(cat "$x" 2>/dev/null)"
fi
if [ "$(mode "$c")" = 600 ] && [ "$(mode "$x")" = 600 ]; then pass "(M1) both new files are mode 0600"; else fail "(M1) modes: claude $(mode "$c"), codex $(mode "$x")"; fi
if toml_ok "$x"; then pass "(M6) fresh config.toml parses as TOML"; else fail "(M6) fresh config.toml does not parse"; fi

# (M4) idempotent
cp "$c" "$tmp/c1"; cp "$x" "$tmp/x1"
merge "$H"
if [ "$rc" -eq 0 ] && cmp -s "$c" "$tmp/c1" && cmp -s "$x" "$tmp/x1" && [ "$(grep -c unchanged "$tmp/merge.out")" = 2 ]; then
  pass "(M4) a second run leaves both files byte-identical and says so"
else
  fail "(M4) second run changed something: $(cat "$tmp/merge.out")"
fi

# (M2) existing ~/.claude.json
H="$tmp/home-claude"; mkdir -p "$H"
cat >"$H/.claude.json" <<'EOF'
{"numStartups": 42, "projects": {"/x": {"allowedTools": ["Bash"]}},
 "mcpServers": {"github": {"type": "http", "url": "https://example.invalid/mcp"},
                "playwright": {"type": "stdio", "command": "npx", "args": ["@playwright/mcp@0.0.1"]}}}
EOF
chmod 644 "$H/.claude.json"
merge "$H"
if [ "$rc" -eq 0 ] && jq -e --slurpfile s "$CLAUDE_SRC" '
    .numStartups == 42 and .projects["/x"].allowedTools == ["Bash"]
    and .mcpServers.github.url == "https://example.invalid/mcp"
    and .mcpServers.playwright == $s[0].mcpServers.playwright' "$H/.claude.json" >/dev/null; then
  pass "(M2) existing ~/.claude.json: other keys and servers kept, stale playwright replaced"
else
  fail "(M2) ~/.claude.json after merge: $(cat "$H/.claude.json")"
fi
if [ "$(mode "$H/.claude.json")" = 644 ]; then pass "(M2) an existing file keeps its mode (0644)"; else fail "(M2) mode became $(mode "$H/.claude.json")"; fi

# (M3) existing config.toml, block replaced in place
H="$tmp/home-codex"; mkdir -p "$H/.codex"
cat >"$H/.codex/config.toml" <<'EOF'
model = "gpt-5"

[projects."/home/agent/src"]
trust_level = "trusted"

# BEGIN dotfiles agent-mcp (Home Manager writes this block; edit agent-mcp/codex.toml instead)
[mcp_servers.playwright]
command = "old"
# END dotfiles agent-mcp

[mcp_servers.other]
command = "other-mcp"
EOF
merge "$H"
x="$H/.codex/config.toml"
if [ "$rc" -eq 0 ] && [ "$(grep -c '^\[mcp_servers.playwright\]' "$x")" = 1 ] && ! grep -q 'command = "old"' "$x" &&
  grep -qx 'command = "playwright-mcp"' "$x" && grep -qx 'trust_level = "trusted"' "$x" &&
  grep -qx 'command = "other-mcp"' "$x" && grep -qx 'model = "gpt-5"' "$x"; then
  pass "(M3) existing config.toml: other lines kept, the managed block replaced, one playwright table"
else
  fail "(M3) config.toml after merge: $(cat "$x")"
fi
if toml_ok "$x"; then pass "(M6) merged config.toml parses as TOML"; else fail "(M6) merged config.toml does not parse: $(cat "$x")"; fi
cp "$x" "$tmp/x2"; merge "$H"
if cmp -s "$x" "$tmp/x2"; then pass "(M4) config.toml with other tables: second run byte-identical"; else fail "(M4) config.toml changed on the second run"; fi

# (M5) files the merge must not touch
H="$tmp/home-hands-off"; mkdir -p "$H/.codex"
printf '{ not json' >"$H/.claude.json"
printf '[mcp_servers.playwright]\ncommand = "my-own"\n' >"$H/.codex/config.toml"
cp "$H/.claude.json" "$tmp/c5"; cp "$H/.codex/config.toml" "$tmp/x5"
merge "$H"
if [ "$rc" -eq 0 ] && cmp -s "$H/.claude.json" "$tmp/c5" && grep -q 'warning: .*\.claude\.json is not a JSON object' "$tmp/merge.out"; then
  pass "(M5) an unparsable ~/.claude.json is left byte-identical, with a warning, exit 0"
else
  fail "(M5) unparsable ~/.claude.json: rc=$rc $(cat "$tmp/merge.out")"
fi
if cmp -s "$H/.codex/config.toml" "$tmp/x5" && grep -q 'warning: .*mcp_servers.playwright outside the managed block' "$tmp/merge.out"; then
  pass "(M5) an owner-declared [mcp_servers.playwright] is left byte-identical, with a warning"
else
  fail "(M5) owner-declared playwright table: $(cat "$H/.codex/config.toml") $(cat "$tmp/merge.out")"
fi
if ! ls "$H"/.claude.json.agent-mcp.* "$H"/.codex/config.toml.agent-mcp.* >/dev/null 2>&1; then
  pass "(M5) no temp file is left behind"
else
  fail "(M5) temp files left: $(ls "$H"/.claude.json.agent-mcp.* "$H"/.codex/config.toml.agent-mcp.* 2>/dev/null)"
fi
env -i HOME="$tmp" PATH="$PATH" bash "$MERGE" >/dev/null 2>&1
if [ "$?" -eq 1 ]; then pass "(M5) a bad invocation exits 1"; else fail "(M5) a bad invocation did not exit 1"; fi

echo "playwright-mcp: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
