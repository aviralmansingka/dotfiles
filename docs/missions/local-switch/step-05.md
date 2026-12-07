# local-switch S05: Switch every long-lived host the new way (runbook)

Mission: `6_missions/dotfiles/local-switch` (vault). Branch: `mission/local-switch`.

**Status: pending owner.** Every step below runs on a real host, and no mission session can
reach the homelab, the devbox or the Mac. Nothing here has been run or verified. The commander
approved checkpoint C01, the homelab switch, on two conditions, which are the prerequisites
below.

> **Main cannot switch the homelab yet.** Main has no `homelab` output until
> dotfiles/nix-common-core S03/S04 renames the outputs; main still has `remote`.
> `just switch` accepts only `macbook`, `devbox`, `homelab` or `fleet`, so it rejects `remote`.
> With `homelab` in the profile file, it fails at flake evaluation with a missing attribute.
> Either way nothing is activated. Run this runbook only after the rename merges.

## 0. Prerequisites (each host)

| # | Check | Command | Expected |
|---|---|---|---|
| P1 | nix-common-core S03 and S04 merged on main | `cd ~/dotfiles && git pull --ff-only && git log --oneline -20 \| grep 'nix-common-core S0[34]'` | both lines present |
| P2 | the host's output exists | `nix eval --raw .#homeConfigurations.<profile>.activationPackage.drvPath` (`<profile>` = `homelab` or `devbox`) | a `/nix/store/…drv` path, exit 0 |
| P3 | the push-deploy removal and `just switch` are on main | `just --summary \| tr ' ' '\n' \| grep -x switch` | `switch` |
| P4 | the profile file exists | `cat ~/.config/fleet/profile` | `homelab` on the homelab, `devbox` on the devbox |

If P4 fails, write the file once:

```
mkdir -p ~/.config/fleet && echo homelab > ~/.config/fleet/profile   # on the homelab
mkdir -p ~/.config/fleet && echo devbox  > ~/.config/fleet/profile   # on the devbox
```

The checkout only sees git-tracked files. A new untracked file needs `git add` before
`just switch` picks it up.

## 1. Homelab (C01 approved, with conditions)

The homelab runs OpenBao and the provisioner. Do the build first, and switch only if it succeeds
(C01 condition 2).

```
cd ~/dotfiles
before=$(home-manager generations | wc -l); echo "generations before: $before"

just switch-build; echo rc=$?           # expect rc=0; prints "profile: homelab"; activates nothing
test "$(home-manager generations | wc -l)" = "$before" && echo "build added no generation"

just switch; echo rc=$?                 # expect rc=0; prints "profile: homelab" and "generation: …"
after=$(home-manager generations | wc -l); echo "generations after: $after"   # expect before+1
home-manager generations | head -1      # expect today's date, the id `just switch` printed
```

If the switch changes nothing, home-manager reuses the current generation and `after` equals
`before`. Record that case as "no change".

### Acceptance (2) on the homelab: OpenBao and the Pi daemons

```
bao status; echo rc=$?                  # expect "Sealed  false"; rc=0
```

`Sealed true` is a check item, not an expected result. OpenBao is a Home Manager user unit
(`nix/services/openbao.nix`). Its unattended unseal is the oneshot `openbao-unseal.service`,
which runs after sops-nix. If OpenBao reports sealed, run:

```
systemctl --user restart openbao-unseal
systemctl --user status openbao-unseal --no-pager   # expect: exited successfully
bao status                                          # expect "Sealed  false"
```

If it is still sealed, follow the unseal runbook in `docs/secrets.md`.

Daemons. The commander confirmed these five as the homelab's Pi daemons: `pi-stt-worker`,
`pi-telegram`, `pi-whatsapp`, `whatsapp-bridge` and `vault-auto-sync`. `semianalysis-sync` is a
timer, so it is checked separately. Confirm the set against what the profile actually
installed, then check each unit:

```
systemctl --user list-units --type=service --all 'pi-*' 'whatsapp-bridge*' 'vault-auto-sync*' --no-pager
# confirm the five appear, and record any that are missing or extra
for u in pi-stt-worker pi-telegram pi-whatsapp whatsapp-bridge vault-auto-sync; do
  printf '%s ' "$u"; systemctl --user is-active "$u"
done                                    # expect "active" five times
systemctl --user list-timers 'semianalysis-sync*' --no-pager   # expect the timer listed with a next run
systemctl --user is-active openbao openbao-serve   # expect active, active
```

Record the list and each unit's state in this artifact when the switch runs.

### Rollback (homelab)

```
home-manager generations                # pick the previous generation's store path
<previous-generation-path>/activate     # re-activates it; no rebuild
bao status                              # re-check, as above
```

Alternatively, check out the previous commit in `~/dotfiles` and run `just switch`.

## 2. Devbox

```
cd ~/dotfiles && git pull --ff-only
cat ~/.config/fleet/profile             # expect devbox
before=$(home-manager generations | wc -l)
just switch-build; echo rc=$?           # expect rc=0; generation count unchanged
just switch; echo rc=$?                 # expect rc=0; prints "profile: devbox" and "generation: …"
home-manager generations | wc -l        # expect before+1 (or equal, if nothing changed)
```

### Acceptance (3) on the devbox: no daemon is active

```
systemctl --user list-units --type=service --state=active 'pi-*' 'whatsapp-bridge*' 'openbao*' --no-pager
# expect: 0 loaded units listed
```

This check depends on nix-common-core S03/S04 having merged and been switched on the devbox. The
owner decided the Pi daemons run only on the homelab, and nix-common-core's devbox profile drops
them. Before that, `nix/services/default.nix` on main still marks the pi-* daemons and
`whatsapp-bridge` "enabled + active" for devbox-aviral. So run this check only after a
`just switch` from a main that includes nix-common-core S03/S04. If any of those daemons is still
active after that switch, record it as a profile gap, not a switch failure.

S01's live checks (4) and (5) also run here; see `step-01.md`:
- (4) an uncommitted test variable appears after `just switch` and is gone after reverting it
- (5) `just switch-build` leaves the generation count unchanged

Rollback is the same as on the homelab.

## 3. Mac (owner, one time) — acceptance (4)

```
mkdir -p ~/.config/fleet && echo macbook > ~/.config/fleet/profile
cd ~/dotfiles && git pull --ff-only
before=$(home-manager generations | wc -l); echo "before: $before"
just switch-build; echo rc=$?           # expect rc=0; count unchanged
just switch; echo rc=$?                 # expect rc=0; prints "profile: macbook" and "generation: …"
home-manager generations | wc -l        # expect before+1
home-manager generations | head -1      # the generation `just switch` printed
```

This needs `macbook` to be a Home Manager output, which is nix-common-core's job; on main it is
still nix-darwin. If `home-manager` is not on PATH yet, use `scripts/bootstrap.sh macbook`
instead of the two `just` lines. It installs Nix only if it is absent, then runs the first
switch with the flake's own home-manager.

## Evidence to record when this runs

For each host:
- every command above, with its exit code;
- the `generation:` line `just switch` printed;
- `home-manager generations | head -3`;
- on the homelab: `bao status` and the daemon list with states;
- on the devbox: the empty active-unit listing.
