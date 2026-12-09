#!/usr/bin/env bash
# Paths: install.sh Brewfile nvim/** nix/modules/** nix/lib/dot-link.nix
set -uo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
INSTALL="${INSTALL_SH:-$REPO/install.sh}"

PASS_C=0 FAIL_C=0
now_ms() { echo $(( $(date +%s%N) / 1000000 )); }
T0="$(now_ms)"
pass() { echo "PASS $1: ${2:-}"; PASS_C=$((PASS_C + 1)); }
fail() { echo "FAIL $1: ${2:-}"; FAIL_C=$((FAIL_C + 1)); }

DOTFILE_PACKAGES="profile tmux nvim starship ghostty aerospace rex gh-dash tuicr agents pi git"

phase_lint() {
  if bash -n "$INSTALL" 2>/dev/null; then pass "lint/bash-n" "install.sh parses"
  else fail "lint/bash-n" "bash -n rejected install.sh"; fi
}

NVIM_ROOT_ALLOWLIST="|.config|.markdownlint-cli2.yaml|"
phase_pkgshape() {
  local entries e bad=0
  entries=$(git -C "$REPO" ls-files -- nvim | sed 's|^nvim/||' | cut -d/ -f1 | sort -u)
  [ -n "$entries" ] || fail "pkgshape/nvim-root" "no tracked files under nvim/"
  while read -r e; do
    [ -n "$e" ] || continue
    case "$NVIM_ROOT_ALLOWLIST" in
      *"|$e|"*) ;;
      *) bad=1; fail "pkgshape/nvim-root" "stray entry '$e' at the nvim package root; move it under nvim/.config/ or docs/" ;;
    esac
  done <<<"$entries"
  local keep
  for e in .config .markdownlint-cli2.yaml; do
    keep=$(git -C "$REPO" ls-files -- "nvim/$e")
    [ -n "$keep" ] || { bad=1; fail "pkgshape/nvim-root" "allowlisted entry '$e' is no longer tracked; drop it from NVIM_ROOT_ALLOWLIST"; }
  done
  [ "$bad" = 0 ] && pass "pkgshape/nvim-root" "nvim package root holds only .config + the intentional markdownlint file"
  return 0
}

phase_coverage() {
  local p
  for p in $DOTFILE_PACKAGES; do
    if [ -z "$(git -C "$REPO" ls-files -- "$p")" ]; then
      fail "coverage/$p" "no tracked files under $p/ (drop it from DOTFILE_PACKAGES?)"
    elif grep -rqE "dotLink(With [^\"]*)? +\"[^\"]+\" +\"$p/" "$REPO/nix/modules"; then
      pass "coverage/$p" "linked by a dotLink in nix/modules"
    else
      fail "coverage/$p" "no dotLink in nix/modules names a source under $p/"
    fi
  done
  if git -C "$REPO" ls-files --error-unmatch scripts/stow-packages scripts/stow-packages-darwin .stowrc >/dev/null 2>&1 ||
    [ -e "$REPO/scripts/stow-packages" ] || [ -e "$REPO/scripts/stow-packages-darwin" ]; then
    fail "coverage/no-stow-lists" "a stow package list is back"
  else
    pass "coverage/no-stow-lists" "no stow package list in the repository"
  fi
}

phase_guards() {
  local guard_line
  guard_line() {
    local n gn
    n=$(grep -nE "$1" "$INSTALL" | head -1 | cut -d: -f1)
    if [ -z "$n" ]; then fail "guards/$1" "step not found in install.sh"; return; fi
    gn=$(head -n $((n - 1)) "$INSTALL" | tail -n "${3:-3}" | grep -nE "$2" | tail -1 | cut -d: -f1)
    if [ -n "$gn" ]; then pass "guards/$1" "guarded by $2"
    else fail "guards/$1" "no $2 guard within ${3:-3} lines above (set -e abort risk)"; fi
  }

  local leaks
  leaks=$(grep -nE '^[[:space:]]*(sudo[[:space:]]+)?(brew bundle|npm (install|ci)|cargo install|go install|git clone|rustup|pip install|snap install)' "$INSTALL" || true)
  if [ -z "$leaks" ]; then
    pass "guards/no-installers" "install.sh runs no package or plugin installer"
  else
    fail "guards/no-installers" "installer step returned to install.sh: $leaks"
  fi

  leaks=$(grep -niE '\bstow\b|^[[:space:]]*ln -s' "$INSTALL" || true)
  if [ -z "$leaks" ]; then
    pass "guards/no-link-tool" "install.sh links no file (the profile's dotLinks do)"
  else
    fail "guards/no-link-tool" "install.sh places files again: $leaks"
  fi

  if grep -q 'scripts/bootstrap.sh' "$INSTALL" &&
    ! grep -qE 'install\.determinate\.systems|nixos\.org/nix/install' "$INSTALL"; then
    pass "guards/nix-bootstrap" "install.sh delegates the Nix install to scripts/bootstrap.sh"
  else
    fail "guards/nix-bootstrap" "install.sh fetches a Nix installer itself or no longer calls scripts/bootstrap.sh"
  fi

  if grep -qE '"\$DOTFILES_DIR/scripts/pi-mcp-adapter-patch" \|\| true' "$INSTALL"; then
    pass "guards/pi-mcp-adapter-patch" "install.sh runs the patch, non-fatally"
  else
    fail "guards/pi-mcp-adapter-patch" "install.sh no longer runs scripts/pi-mcp-adapter-patch (|| true)"
  fi

  guard_line 'gh extension install' 'command -v gh'
}

PHASES=(lint pkgshape coverage guards)
for ph in "${PHASES[@]}"; do
  echo "-- phase: $ph"
  t0="$(now_ms)"
  "phase_$ph"
  echo "   (${ph}: $(( $(now_ms) - t0 )) ms)"
done

TOTAL_MS=$(( $(now_ms) - T0 ))
if [ "$TOTAL_MS" -le 60000 ]; then pass "sla/total" "suite finished in ${TOTAL_MS} ms (< 60 s)"
else fail "sla/total" "suite took ${TOTAL_MS} ms (> 60 s)"; fi

echo "== test-install-smoke: ${#PHASES[@]} phases — $PASS_C pass, $FAIL_C fail — ${TOTAL_MS} ms"
[ "$FAIL_C" -eq 0 ] || exit 1
exit 0
