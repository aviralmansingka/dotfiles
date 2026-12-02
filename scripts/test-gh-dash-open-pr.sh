#!/usr/bin/env bash
set -euo pipefail

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
helper="$repo_root/gh-dash/.local/bin/gh-dash-open-pr"
config="$repo_root/gh-dash/.config/gh-dash/config.yml"
test_dir=$(mktemp -d)
trap 'rm -rf "$test_dir"' EXIT

ruby -ryaml -e '
  config = YAML.safe_load(File.read(ARGV.fetch(0)))
  bindings = config.fetch("keybindings").fetch("prs").to_h { |item| [item.fetch("key"), item] }
  expected = {
    "C" => {
      "key" => "C",
      "name" => "tuicr review",
      "command" => "tuicr pr \"{{.RepoName}}\#{{.PrNumber}}\" --no-update-check"
    },
    "O" => {
      "key" => "O",
      "name" => "review PR in a worktree",
      "command" => "gh-dash-open-pr \"{{.RepoPath}}\" \"{{.RepoName}}\" \"{{.PrNumber}}\""
    }
  }
  expected.each do |key, binding|
    abort "unexpected #{key} binding: #{bindings[key].inspect}" unless bindings[key] == binding
  end
  mapping = config.fetch("repoPaths").fetch(":owner/:repo")
  abort "unexpected repository mapping: #{mapping.inspect}" unless mapping == "/Users/aviral/:repo"
  abort "unexpected H binding" if bindings.key?("H")
  puts "CONFIG: C => #{bindings.fetch("C").fetch("command")}; O => #{bindings.fetch("O").fetch("command")}; :owner/:repo => #{mapping}"
' "$config"

bin="$test_dir/bin"
remote="$test_dir/remote.git"
seed="$test_dir/seed"
repo="$test_dir/repo"
home_root="$test_dir/home"
mkdir -p "$home_root"
# macOS reports /private/var; normalize once so path comparisons match.
home_root=$(cd "$home_root" && pwd -P)
export HOME="$home_root"
# The helper places a new checkout under the neutral Rex worktree root.
worktree="$home_root/.local/share/rex/worktrees/repo/pr-42"
rex_log="$test_dir/rex.log"
gh_log="$test_dir/gh.log"
tuicr_log="$test_dir/tuicr.log"
mkdir -p "$bin"

cat >"$bin/gh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >>"$GH_TEST_LOG"
if [[ "$*" != "repo view owner/repo --json sshUrl --jq .sshUrl" ]]; then
  printf 'unexpected gh command: %s\n' "$*" >&2
  exit 1
fi
printf '%s\n' "$GH_TEST_REMOTE"
EOF

cat >"$bin/rex" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
case "${1-} ${2-}" in
  'window new')
    shift 2
    printf 'window-new %s\n' "$*" >>"$REX_TEST_LOG"
    # Rex starts the tab's command in the checkout: run it here so the test
    # observes the same cwd and argv the human would get.
    cwd=
    while (( $# )); do
      case "$1" in
        -s) shift 2 ;;
        -c) cwd=$2; shift 2 ;;
        --) shift; break ;;
        *) shift ;;
      esac
    done
    [[ -n "$cwd" ]] || { printf 'window new without -c\n' >&2; exit 1; }
    ( cd "$cwd" && "$@" )
    printf '{"window_id":"window:test"}\n'
    ;;
  *)
    printf 'unexpected rex command: %s\n' "$*" >&2
    exit 1
    ;;
esac
EOF

cat >"$bin/tuicr" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s|%s\n' "$PWD" "$*" >>"$TUICR_TEST_LOG"
EOF
chmod +x "$bin/gh" "$bin/rex" "$bin/tuicr"

git init -q --bare "$remote"
git init -q "$seed"
git -C "$seed" config user.name Test
git -C "$seed" config user.email test@example.com
printf 'PR version A\n' >"$seed/change.txt"
git -C "$seed" add change.txt
git -C "$seed" commit -qm 'PR A'
oid_a=$(git -C "$seed" rev-parse HEAD)
git -C "$seed" push -q "$remote" "HEAD:refs/pull/42/head"

git init -q "$repo"
git -C "$repo" config user.name Test
git -C "$repo" config user.email test@example.com
printf 'base\n' >"$repo/base.txt"
git -C "$repo" add base.txt
git -C "$repo" commit -qm base

export PATH="$bin:$PATH"
export GH_TEST_LOG="$gh_log" GH_TEST_REMOTE="$remote"
export REX_TEST_LOG="$rex_log" REX_SESSION="session:test"
export TUICR_TEST_LOG="$tuicr_log"
: >"$gh_log"
: >"$rex_log"
: >"$tuicr_log"

"$helper" "$repo" owner/repo 42
repo_id=$(printf '%s' owner/repo | git -C "$repo" hash-object --stdin)
pr_ref="refs/remotes/gh-dash/$repo_id/pull/42"
[[ $(git -C "$repo" rev-parse refs/heads/pr/42) == "$oid_a" ]]
[[ $(git -C "$repo" rev-parse "$pr_ref") == "$oid_a" ]]
[[ $(git -C "$worktree" rev-parse HEAD) == "$oid_a" ]]
[[ $(git -C "$repo" config --get branch.pr/42.ghDashPr) == owner/repo#42 ]]
[[ $(wc -l <"$rex_log" | tr -d ' ') == 1 ]]
fresh_tab=$(head -n 1 "$rex_log")
[[ $fresh_tab == "window-new -s session:test pr 42 --focus=true -c $worktree -- tuicr pr owner/repo#42 --no-update-check" ]]
[[ $(cat "$tuicr_log") == "$worktree|pr owner/repo#42 --no-update-check" ]]
printf 'FRESH: branch=pr/42 head=%s; %s from cwd=%s\n' \
  "${oid_a:0:12}" "$fresh_tab" "$worktree"

: >"$gh_log"
: >"$rex_log"
: >"$tuicr_log"
"$helper" "$repo" owner/repo 42
[[ $(wc -l <"$rex_log" | tr -d ' ') == 1 ]]
repeat_tab=$(head -n 1 "$rex_log")
[[ $repeat_tab == "window-new -s session:test pr 42 --focus=true -c $worktree -- tuicr pr owner/repo#42 --no-update-check" ]]
[[ ! -s "$gh_log" ]]
printf 'REPEAT: %s; no fetch\n' "$repeat_tab"

git -C "$repo" worktree remove --force "$worktree"
printf 'PR version B\n' >"$seed/change.txt"
git -C "$seed" commit -qam 'PR B'
oid_b=$(git -C "$seed" rev-parse HEAD)
git -C "$seed" push -q --force "$remote" "HEAD:refs/pull/42/head"
: >"$rex_log"
: >"$tuicr_log"
"$helper" "$repo" owner/repo 42
[[ $(git -C "$repo" rev-parse refs/heads/pr/42) == "$oid_b" ]]
[[ $(git -C "$repo" rev-parse "$pr_ref") == "$oid_b" ]]
[[ $(git -C "$worktree" rev-parse HEAD) == "$oid_b" ]]
[[ $(wc -l <"$rex_log" | tr -d ' ') == 1 ]]
recreate_tab=$(head -n 1 "$rex_log")
[[ $recreate_tab == "window-new -s session:test pr 42 --focus=true -c $worktree -- tuicr pr owner/repo#42 --no-update-check" ]]
[[ $(cat "$tuicr_log") == "$worktree|pr owner/repo#42 --no-update-check" ]]
printf 'RECREATE: retained branch advanced %s -> %s; %s from cwd=%s\n' \
  "${oid_a:0:12}" "${oid_b:0:12}" "$recreate_tab" "$worktree"

git -C "$repo" worktree remove --force "$worktree"
tree=$(git -C "$repo" rev-parse "$oid_b^{tree}")
local_oid=$(printf 'local work\n' | git -C "$repo" commit-tree "$tree" -p "$oid_b")
git -C "$repo" update-ref refs/heads/pr/42 "$local_oid" "$oid_b"
: >"$rex_log"
if local_error=$("$helper" "$repo" owner/repo 42 2>&1); then
  echo 'expected local-commit collision' >&2
  exit 1
fi
[[ $local_error == 'Branch pr/42 has local commits; refusing to update it' ]]
[[ $(git -C "$repo" rev-parse refs/heads/pr/42) == "$local_oid" ]]
[[ ! -s "$rex_log" ]]
printf 'LOCAL-COMMIT COLLISION: %s; branch preserved at %s\n' "$local_error" "${local_oid:0:12}"
git -C "$repo" update-ref refs/heads/pr/42 "$oid_b" "$local_oid"

: >"$gh_log"
git -C "$repo" config branch.pr/42.ghDashPr other/repo#42
if owner_error=$("$helper" "$repo" owner/repo 42 2>&1); then
  echo 'expected repository-owner collision' >&2
  exit 1
fi
[[ $owner_error == 'Branch pr/42 belongs to other/repo#42, not owner/repo#42' ]]
[[ ! -s "$gh_log" ]]
printf 'OWNER COLLISION: %s; no fetch or worktree action\n' "$owner_error"

git -C "$repo" config --unset branch.pr/42.ghDashPr
git -C "$repo" update-ref -d "$pr_ref"
git -C "$repo" worktree add -q "$worktree" pr/42
: >"$gh_log"
: >"$rex_log"
if checked_out_error=$("$helper" "$repo" owner/repo 42 2>&1); then
  echo 'expected unowned checked-out collision' >&2
  exit 1
fi
[[ $checked_out_error == 'Branch pr/42 is checked out but is not owned by gh-dash' ]]
[[ ! -s "$gh_log" && ! -s "$rex_log" ]]
printf 'CHECKED-OUT COLLISION: %s; no fetch or focus\n' "$checked_out_error"

git -C "$repo" worktree remove --force "$worktree"
if detached_error=$("$helper" "$repo" owner/repo 42 2>&1); then
  echo 'expected unowned retained-branch collision' >&2
  exit 1
fi
[[ $detached_error == 'Branch pr/42 already exists outside a worktree' ]]
printf 'RETAINED COLLISION: %s; branch preserved at %s\n' "$detached_error" "${oid_b:0:12}"
