# local-switch S01: Host identity and `just switch`

Mission: `6_missions/dotfiles/local-switch` (vault). Branch: `mission/local-switch`.

## Changes

- `scripts/switch` (new): reads `${FLEET_PROFILE_FILE:-$HOME/.config/fleet/profile}`,
  trims whitespace, checks the name against `macbook devbox homelab fleet` (the final
  output names from dotfiles/nix-common-core; the flake is not evaluated), then runs
  `home-manager switch --flake <absolute checkout>#<profile>`, so uncommitted edits apply.
  `--build` runs `home-manager build` with the same flake reference. It prints the profile
  before switching and the first line of `home-manager generations` after.
  Refusals (stderr, exit 1):
  - `switch: no profile file at <path>; write one of: macbook devbox homelab fleet (...)`
  - `switch: unknown profile 'X' in <path>; valid profiles: macbook devbox homelab fleet`
- `justfile`: `switch` and `switch-build` recipes (thin wrappers over `scripts/switch`);
  header comment leads with them. Existing deploy/plan/targets recipes are untouched
  (S04 deletes them).
- `scripts/test-just-switch.sh` (new, `# Paths:` header): stub `home-manager` on PATH
  recording argv, temporary HOME, exact-argv assertions; each case runs the script
  directly and through `just`. Without `just` the recipe layer SKIPs (FAILs under
  `STRICT=1`), matching `test-just-build.py`.
- `docs/ci-tests/just-switch.md` + index row in `docs/ci-tests/README.md`.
- `docs/nix-profiles.md`: "Switching the host you are on" subsection.

## Checks

| Command | Exit | Tail |
|---|---|---|
| `scripts/test-just-switch.sh` (the step's `cmd:` check) | 0 | `13 passed, 0 failed, 0 skipped` |
| `STRICT=1 scripts/test-just-switch.sh` | 0 | `13 passed, 0 failed, 0 skipped` |
| `shellcheck scripts/switch scripts/test-just-switch.sh` | 0 | (no output) |
| `bash -n scripts/switch && bash -n scripts/test-just-switch.sh` | 0 | (no output) |
| `node scripts/test-ci-self.mjs` | 0 | CI discovery accepts the new suite |
| `python3 scripts/test-just-build.py` | 0 | 9/9 |

Test output:

```
PASS script switch: missing profile file (exit 1)
PASS script switch-build: missing profile file (exit 1)
PASS script switch: unknown profile (exit 1)
PASS script switch-build: unknown profile (exit 1)
PASS script switch: valid profile (switch --flake /home/user/dotfiles#devbox|generations|)
PASS script switch-build: valid profile (build --flake /home/user/dotfiles#devbox)
PASS script: FLEET_PROFILE_FILE override
PASS just switch: missing profile file (exit 1)
PASS just switch-build: missing profile file (exit 1)
PASS just switch: unknown profile (exit 1)
PASS just switch-build: unknown profile (exit 1)
PASS just switch: valid profile (switch --flake /home/user/dotfiles#devbox|generations|)
PASS just switch-build: valid profile (build --flake /home/user/dotfiles#devbox)
---
13 passed, 0 failed, 0 skipped
```

Acceptance (1)–(3) map to the missing-file, unknown-profile and valid-profile cases above.

## Break proofs

Each break edited `scripts/switch`, ran the suite, and restored the file (verified with `cmp`).

| Break | Exit | Result | Failing assertion |
|---|---|---|---|
| Drop the missing-file check | 1 | 9 passed, 4 failed | `FAIL script switch: missing profile file: stderr does not say 'no profile file at …/.config/fleet/profile'` |
| Drop the valid-name check | 1 | 9 passed, 4 failed | `FAIL script switch: unknown profile: exit 0, want non-zero` |
| `build` → `switch` in switch-build | 1 | 10 passed, 3 failed | `FAIL script switch-build: valid profile: home-manager argv was [switch --flake …#devbox], want [build --flake …#devbox]` |

## Pending on dotfiles/nix-common-core S03/S04

The flake on main still names its outputs `remote`, `remote-devbox`, `macbook`
(nix-darwin). `just switch` resolves against the final names, so a real switch works
once nix-common-core renames the outputs and makes `macbook` a Home Manager output.

## Live verification — pending owner

1. Write the profile file by hand (part of this step's instructions):
   ```
   # on devbox
   mkdir -p ~/.config/fleet && echo devbox > ~/.config/fleet/profile
   # on homelab
   mkdir -p ~/.config/fleet && echo homelab > ~/.config/fleet/profile
   ```
   Expected: `cat ~/.config/fleet/profile` prints the host's name.
2. Acceptance (4), on devbox, after nix-common-core merges:
   ```
   cd ~/dotfiles   # the checkout
   # add e.g. home.sessionVariables.LOCAL_SWITCH_TEST = "1"; to the devbox host module, uncommitted
   just switch; echo rc=$?                     # expect rc=0, prints profile: devbox and a new generation
   zsh -l -c 'echo $LOCAL_SWITCH_TEST'          # expect 1
   git checkout -- <host module>; just switch   # expect rc=0
   zsh -l -c 'echo ${LOCAL_SWITCH_TEST:-unset}' # expect unset
   ```
3. Acceptance (5), on devbox:
   ```
   before=$(home-manager generations | wc -l)
   just switch-build; echo rc=$?                # expect rc=0
   after=$(home-manager generations | wc -l)
   test "$before" = "$after" && echo unchanged  # expect unchanged
   ```
