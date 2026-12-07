# Fleet secrets — runbook

Four operations on the sops-managed fleet secrets, each with the commands, the
expected output, and the proof that it worked. Read the architecture section
first: the runbooks assume it.

The design is recorded in the mission artifacts. This file is the operator's
copy: what is true now, and what to type.

## The architecture, as it is

| Piece | Where it is |
| --- | --- |
| Ciphertext | `secrets/homelab.yaml`, `secrets/probe.yaml` — tracked, one sops file per host; devbox's and macbook's own sops files, one per host beside these, do not exist yet: the owner creates each with its first `just bao-rotate` (see "One access file per host" and `docs/missions/openbao-secret-delivery/step-02.md`) |
| Recipients | `.sops.yaml`, one `creation_rules` entry per file, `path_regex` anchored at the file name |
| admin identity | this Mac, `~/.config/sops/age/keys.txt`, 189 bytes, mode 0400, recipient `age1pnuqwh5esr7cfz6q7re5xf8rjch47twtrmfpgxtgsgclf9h50edshlf3hg` |
| lab identity | the homelab, `~/.config/sops/age/keys.txt`, 189 bytes, mode 0400, `avirus:avirus`, recipient `age12yxjvnql2ecdrsd9jz465zhs3n6expd79jzksjf2ntjhxmsry90qmv85my` |
| probe identity | minted by cloud-init on first boot (`ops/terraform/probe.tf`), `~/.config/sops/age/keys.txt`, 0600, owner `ubuntu`; its recipient is not in `.sops.yaml` yet |
| Consumer secrets | `pi-stt-worker.env` (229 B), `pi-telegram.env` (1448 B), `pi-whatsapp.env` (390 B) — keys of `secrets/homelab.yaml`, declared in `nix/modules/control-plane/default.nix` with `mode = "0400"` |
| Guard | `just secrets-check` — offline, key-free, no sops binary |
| CI guard | `scripts/test-sops-secrets.py` (see `docs/ci-tests/sops-secrets.md`) |

The admin recipient is on every rule. It is the only identity that can read
the whole fleet from a machine that is not a member, so losing it loses the
fleet. Its 1Password backup is **still outstanding** (see open items).

### How a host reads its secrets

sops-nix's Home Manager module installs one user oneshot, `sops-nix.service`.
It runs `sops-install-secrets` as the login user, writes each declared secret
into `$XDG_RUNTIME_DIR/secrets.d/<generation>/<name>` with the declared mode,
and `~/.config/sops-nix/secrets/<name>` is a symlink into it. The three
migrated units carry `After=` and `Wants=` on `sops-nix.service`, so they never
race the decryption at login, and a missing file is now a loud failure rather
than a silently empty environment.

`secrets.d` is tmpfs: it is gone at reboot and republished by the next
activation.

Two consequences the runbooks rely on:

- A host decrypts with the key file its profile names. The remote profile
  names `~/.config/sops/age/keys.txt` for every Linux host
  (`nix/modules/linux/default.nix`), the MacBook names the same path for the
  admin key (`nix/modules/macbook/home.nix`). The SSH host key is **not** fleet
  identity any more.
- **Editing a secrets file changes nothing on a host** until the next
  activation. The value reaches the host at the next `just switch` run on that
  host, and the running process picks it up only at a `systemctl --user restart`.

### What not to type on this Mac

Lab commands and Mac commands look alike and are not. This block was written
for the homelab and ran on the Mac; it destroyed the admin identity:

```sh
rm -f ~/.config/sops/age/keys.txt
nix run nixpkgs#ssh-to-age -- -private-key -i ~/.tmp-hostkey > ~/hostkey.age   # 0 bytes on macOS
install -m 400 ~/hostkey.age ~/.config/sops/age/keys.txt.new
mv -f ~/.config/sops/age/keys.txt.new ~/.config/sops/age/keys.txt
```

macOS has no `/etc/ssh/ssh_host_ed25519_key`, so the conversion yields an empty
file, and an empty 0400 file satisfies every mode-and-owner check. The guard
that catches it is `age-keygen -y <file>`: it must print the recipient on the
rule. An empty file prints `no identities found`.

## Runbook 1 — add a host

A host joins when an identity on that host is a recipient of the file it
decrypts. The fleet mints identities per machine; host-key derivation is
retired (`.sops.yaml` says why).

**1. Mint the identity on the host.** This runs on the host, not here:

```sh
install -d -m 700 ~/.config/sops/age
age-keygen -o ~/.config/sops/age/keys.txt
chmod 400 ~/.config/sops/age/keys.txt
stat -c '%s bytes, %a, %U: %n' ~/.config/sops/age/keys.txt
age-keygen -y ~/.config/sops/age/keys.txt
```

Expected: `189 bytes, 400, avirus: …` and one `age1…` recipient on stdout.
`age-generate` arrives with the host's first switch (`sops` and `ssh-to-age` are
in `home.packages`); on a box with no Nix yet, prefix the command with
`nix shell nixpkgs#age -c`. If the size is not 189 bytes, or `age-keygen -y`
prints `no identities found`, delete the file and mint again — do not install
an unproven key.

**2. Add the recipient to the right rule.** One rule per secrets file:

- the homelab: append the recipient to the `secrets/homelab.yaml` rule in
  `.sops.yaml`, keeping the admin recipient;
- the probe: `just secrets-probe-recipient` prints its recipient and
  `just secrets-probe-add` writes it into the rule, then re-wraps the file.
  `--dry-run` prints the plan and changes nothing;
- a new host that needs its own file: add a `creation_rules` entry whose
  `path_regex` is anchored at the file name, **and** the file itself, **and**
  the module that names it (`sops.defaultSopsFile`, plus `sops.secrets` with
  `mode = "0400"`). A rule with no file fails the guard, by design.

**3. Re-wrap the file for the new recipient set.** From the repo root, where a
recipient identity is available — this Mac, with the admin key:

```sh
cd ~/.herdr/worktrees/dotfiles/mission-sops-secrets
sops updatekeys -y secrets/homelab.yaml
just secrets-check
grep -o 'recipient: age1[a-z0-9]*' secrets/homelab.yaml | sort -u
```

`updatekeys` re-wraps the existing data key; no value is touched. Expected:
sops reports the file updated, `just secrets-check` prints
`ok secrets/homelab.yaml`, `ok secrets/probe.yaml` and the admin recipient
line, and the grep lists exactly the recipients the rule now carries — the new
one included. If the grep is missing it, the rule was edited and the file was
not re-wrapped; the guard fails with the same message.

`-y` is not cosmetic: without it sops asks `Is this okay? (y/n)` and a
non-interactive caller reads that as a failure.

**4. Switch the host.** Push the commit, then on the host itself, in its
checkout:

```sh
cd ~/dotfiles && git pull --ff-only && just switch
```

Expected: `profile: <profile> (from …/.config/fleet/profile)`, a
`generation:` line, and exit 0. A host with no Nix or checkout yet runs
`scripts/bootstrap.sh <profile>` from a fresh clone instead, which installs Nix
and does the first switch. A provisioned fleet host is never switched again: it
stays on the revision it was created at, so a recipient change for one means a
new host at the new revision (the provisioner runs `bootstrap.sh` there with
profile `fleet`).

**5. Prove it on the host.** A `0400` secret is the acceptance item; sizes are
the three migrated env files.

```sh
ssh <host> 'systemctl --user show sops-nix -p Result -p ExecMainStatus'
ssh <host> 'for s in pi-stt-worker pi-telegram pi-whatsapp; do
  stat -c "%a %U %s %n" "$(readlink -f ~/.config/sops-nix/secrets/$s.env)"; done'
```

Expected: `Result=success`, `ExecMainStatus=0`; then three lines reading
`400 avirus 229 …`, `400 avirus 1448 …`, `400 avirus 390 …`. A host with no
declared secrets proves the identity instead, without printing a value:

```sh
ssh <host> 'cd ~/dotfiles && sops decrypt --extract "[\"pi-telegram.env\"]" secrets/homelab.yaml | wc -c'
```

Expected: `1448`. `no identity matched any of the recipients` means the
recipient and the key file disagree — step 1 was not the key that is on the
rule.

## Runbook 2 — rotate a value

**1. Edit through sops.** Never open the file with an editor directly — that is
how plaintext lands on disk and in git history.

```sh
cd ~/.herdr/worktrees/dotfiles/mission-sops-secrets
just secrets-edit secrets/homelab.yaml
```

This runs `sops secrets/homelab.yaml`, decrypts into `$EDITOR`, and re-encrypts
on save; the file is ciphertext on disk the whole time. Needs `sops` on PATH
and a TTY; press nothing but the value edit, because a merge conflict in a
`sops:` block is unrecoverable.

A migrated key holds a whole env file as one value, so the edit replaces the
block of `KEY=value` lines. Keep every key the unit reads — a missing line
restarts the daemon with a gap.

**2. Verify the decrypt-back digest.** Do not trust the editor save; read the
value back and compare a digest, never the text:

```sh
sha256sum /path/to/new-value.env                       # the plaintext you pasted
sops decrypt --extract '["pi-telegram.env"]' secrets/homelab.yaml | sha256sum
sops decrypt --extract '["pi-telegram.env"]' secrets/homelab.yaml | wc -c
```

Expected: the two digests are identical, and `wc -c` prints the new byte count
against the 1448 the old value had. A digest mismatch means the editor saved
something else — reopen with `just secrets-edit` and fix it before committing.

**3. Commit, switch the host, restart the consumer.** The change is inert
until both halves run:

```sh
git add secrets/homelab.yaml && git commit -m "sops: rotate <name>" && git push
# on homelab, in its checkout:
cd ~/dotfiles && git pull --ff-only && just switch
# back here:
ssh homelab 'systemctl --user restart pi-telegram; sleep 5;
  systemctl --user is-active pi-telegram;
  stat -c "%a %U %s" "$(readlink -f ~/.config/sops-nix/secrets/pi-telegram.env)";
  journalctl --user -u pi-telegram --since "-2 min" --no-pager | tail -5'
```

Expected: `just switch` prints `profile: homelab` and a `generation:` line;
`restart` exit 0; `active`; the
`400 avirus <new size>` line; and a journal whose last lines include
`Started pi-telegram.service - Pi over Telegram daemon.` with no
`Failed to load environment file`.

`Restart=always` restarts the process, not its environment: a rotation without
the restart leaves the daemon running on the old value. The module sets no
`restartUnits`, so the restart is the operator's line.

**4. If the value must not sit in the data key any longer** — a suspected leak
of the old value rather than a routine change — use `sops rotate --in-place`
instead, which gives the file a fresh data key:

```sh
SOPS_AGE_KEY_FILE=~/.config/sops/age/keys.txt just secrets-rotate secrets/homelab.yaml
just secrets-check
```

Expected: `ok secrets/homelab.yaml`, then the same `just switch` on the host and
restart as step 3.
Rotating needs a recipient identity on the machine that runs it; the admin key
is that identity here.

## Runbook 3 — rotate access

Replace a recipient, retire the old one, and prove no consumer broke. Work in
this order: the new recipient goes in before the old one comes out, so there is
never a moment when a file cannot be read.

**1. Find every rule that holds the recipient.**

```sh
grep -n 'age1' .sops.yaml
```

Expected: `age1pnuq…` on both rules (it is the admin key), `age12yxjv…` on the
homelab rule only. That listing is the scope: every file whose rule holds the
recipient must be re-wrapped.

**2. Get the replacement recipient** — see runbook 1 step 1. Verify it with
`age-keygen -y`.

**3. Replace it in `.sops.yaml`,** in every rule from step 1. Keep the admin
recipient on every rule: `just secrets-check` fails with
`no recipient is on every rule, so no single admin key can read the whole fleet`
if it is dropped.

**4. Re-wrap every affected file.**

```sh
sops updatekeys -y secrets/homelab.yaml
sops updatekeys -y secrets/probe.yaml      # only if its rule held the old key
just secrets-check
grep -o 'recipient: age1[a-z0-9]*' secrets/homelab.yaml | sort -u
```

Expected: `just secrets-check` is green, and the grep output is exactly the new
recipient set: no line for the retired key. A rule edited without `updatekeys`
still decrypts for the old key and fails the guard with
`rule recipients missing from the file (age1…)`.

**5. Prove the retired identity is out,** on a machine that still holds it:

```sh
sops decrypt secrets/homelab.yaml
```

Expected: a failure —
`Recovery failed because no master key was able to decrypt the file.` — and
nothing on stdout. If it decrypts, that file was not re-wrapped in step 4.

**6. Prove no consumer broke.** Switch each host and check every consumer,
because a re-wrap that missed one file leaves that host unable to decrypt at
activation:

```sh
# on homelab, in its checkout, after pushing the re-wrapped files:
cd ~/dotfiles && git pull --ff-only && just switch
# back here:
ssh homelab 'systemctl --user show sops-nix -p Result -p ExecMainStatus;
  systemctl --user is-active pi-stt-worker pi-telegram pi-whatsapp;
  for s in pi-stt-worker pi-telegram pi-whatsapp; do
    stat -c "%a %U %s" "$(readlink -f ~/.config/sops-nix/secrets/$s.env)"; done'
```

Expected: `Result=success`, `ExecMainStatus=0`; three `active`; three
`400 avirus` lines with the sizes 229 / 1448 / 390. Any
`Failed to decrypt` or `no identity matched` line in the switch output means
the host's own recipient left the rule before its file was re-wrapped.

**7. Retire the key material last.** Delete the old key file on the host that
held it only after step 6 is green, and re-mint that host's identity through
runbook 1 if it still needs access.

## Runbook 4 — recover from a lost key

The S02 incident, as a procedure: the Mac identity was destroyed by a
lab-intended command block that ran on the wrong machine, and an empty 0400 key
file satisfied every check until a decrypt failed.

**1. Establish what is lost.** Do not re-run anything that writes the key path.

```sh
ls -l ~/.config/sops/age/keys.txt
stat -c '%s bytes' ~/.config/sops/age/keys.txt
age-keygen -y ~/.config/sops/age/keys.txt
```

Expected on a lost key: a 0-byte file, and `age-keygen -y` printing
`no identities found`. A missing file prints `open …: no such file or
directory`. Both mean the same thing: mint a new identity.

**2. Mint the new admin key,** on this Mac only:

```sh
install -d -m 700 ~/.config/sops/age
age-keygen -o ~/.config/sops/age/keys.txt
chmod 400 ~/.config/sops/age/keys.txt
stat -c '%s bytes, %a' ~/.config/sops/age/keys.txt
age-keygen -y ~/.config/sops/age/keys.txt
```

Expected: `189 bytes, 400` and one `age1…` recipient. That recipient is the new
admin key. Do not go on until both are true — the last incident installed an
empty file that passed a `stat` check.

**3. Put the new recipient on every rule** in `.sops.yaml`, in place of the
lost one. The lab's recipient (`age12yxjv…`) stays where it is.

**4. Re-wrap both files.** Neither can use the lost key, so the wrap has to
run where a surviving recipient identity lives.

*`secrets/homelab.yaml` — the lab's key still reads it,* so re-wrap on the
homelab:

```sh
ssh homelab 'cd ~/dotfiles && sops updatekeys -y secrets/homelab.yaml'
```

Expected: sops reports the file updated and the local
`grep -o 'recipient: age1[a-z0-9]*' secrets/homelab.yaml | sort -u` now lists
the new admin recipient and the lab's. Copy the file back to this checkout if
the lab ran it on its own copy — the two must be byte-identical, so
`sha256sum` both and compare.

If no recipient identity survives anywhere, the file's data key is gone and the
values are unrecoverable: rebuild it from the plaintext sources with
`sops encrypt --age <recipients>`, as S02 did from the lab's env files, then
confirm every consumer key is present.

*`secrets/probe.yaml` — nothing reads it,* because its rule carried only the
lost admin key. Rebuild the dummy value the record names:

```sh
umask 077
printf 'dummy: probe-rebuilt-after-admin-key-remint\n' > /tmp/probe.plain.yaml
sops encrypt --filename-override secrets/probe.yaml \
  --input-type yaml --output-type yaml /tmp/probe.plain.yaml > secrets/probe.yaml
shred -u /tmp/probe.plain.yaml 2>/dev/null || rm -f /tmp/probe.plain.yaml
```

`--filename-override` matters: `path_regex` matches the tracked path, not the
temporary file. When a probe instance exists, `just secrets-probe-add` gives it
a recipient and the next rebuild is a re-wrap instead.

**5. Verify, then back the new key up before anything uses it.**

```sh
just secrets-check
SOPS_AGE_KEY_FILE=~/.config/sops/age/keys.txt sops decrypt secrets/probe.yaml
SOPS_AGE_KEY_FILE=~/.config/sops/age/keys.txt \
  sops decrypt --extract '["pi-telegram.env"]' secrets/homelab.yaml | wc -c
```

Expected: `ok secrets/homelab.yaml`, `ok secrets/probe.yaml` and the new admin
recipient on the guard's last line; `dummy: probe-rebuilt-after-admin-key-remint`;
and `1448` for the lab's file. Then **copy the key file into 1Password**
before the next switch, before the next secret, before anything else touches
it. One copy on one disk is exactly the state that cost the fleet the previous
identity, and no repository change can fix it.

**6. Switch the hosts and prove the consumers** with runbook 3 step 6 (`just
switch` on each host).

## OpenBao on the tailnet

OpenBao on the homelab (`nix/services/openbao.nix`) binds loopback only, on
two listeners:

| Listener | Who uses it | Forwarded-for |
| --- | --- | --- |
| `127.0.0.1:8200` (cluster 8201) | everything on the host: `BAO_ADDR`, `openbao-unseal`, `openbao-snapshot`, `openbao-agents`, `openbao-fleet-token`, the fleet provisioner (`openbao.address` in its `service.yaml`) | none; the audit log shows `127.0.0.1` |
| `127.0.0.1:8210` (cluster 8211) | `tailscale serve` only | trusts `127.0.0.1`, rejects a request without the header or from any other peer |

`openbao-serve.service` (a user oneshot) runs
`tailscale serve --bg --https=8200 http://127.0.0.1:8210`, so remote clients
use `BAO_ADDR=https://<homelab tailnet name>:8200` and TLS ends at the tailnet
certificate in tailscaled. `api_addr` stays `http://127.0.0.1:8200`: one node,
nothing to redirect.

Why the audit log can trust the header: tailscaled's Serve proxy
(`ipn/ipnlocal/serve.go`, `reverseProxy.ServeHTTP` and
`addProxyForwardedHeaders`, the same since at least v1.50) is a Go
`httputil.ReverseProxy` with a `Rewrite` hook. That mode deletes any
client-sent `X-Forwarded-For` before the hook runs, and the hook *sets* it to
the connection's tailnet source address. So OpenBao sees one value, and
`hop_skips` stays 0. The forwarded listener trusts it only from 127.0.0.1, so
a tailnet peer cannot reach 8210 to forge it; a local process can, which is no
more than it can already do on 8200.

One-time owner prerequisites: MagicDNS and HTTPS certificates enabled for the
tailnet, `sudo tailscale set --operator=avirus` on the lab, and the tailnet
grant that limits `homelab:8200` to the workstations, the fleet and the
owner's Mac. `tailscale serve status` on the lab shows the mapping. A new
listener needs a server restart, not the SIGHUP a switch sends, and a restart
re-seals: `systemctl --user restart openbao openbao-unseal`.
`scripts/test-openbao-listeners.py` checks the rendered config offline.

## One access file per host

Each workstation logs in to OpenBao as itself. A fleet host keeps the
credential file the provisioner delivers, and gets no sops file.

| | |
| --- | --- |
| Hosts | the `hosts` list in `nix/services/openbao.nix`: `homelab`, `devbox`, `macbook` |
| Policy | `host-<name>`, from `nix/services/openbao-host-policy.hcl`. It grants read on `secret/data/host/<name>/*` and `secret/metadata/host/<name>/*`, and `auth/token/lookup-self`. The prefix is singular because the fleet provisioner owns `secret/data/hosts/`. |
| Role | `host-<name>`. The token TTL and max TTL are both 15m, with no `default` policy. The SecretID never expires and has unlimited uses. `token_bound_cidrs` and `secret_id_bound_cidrs` are the host's tailnet /32, and each SecretID repeats it. |
| Credential | `openbao-approle.json` = `{"role_id","secret_id"}`, the only key in devbox's and macbook's own sops files (created by the owner with their first `just bao-rotate`; see `docs/missions/openbao-secret-delivery/step-02.md`). In `secrets/homelab.yaml` it sits beside `openbao-init.json`, `openbao-snapshot-token` and the keys S04 has not migrated yet. `scripts/test-sops-secrets.py` enforces the key set of each file. |

The /32 is resolved on the lab when the command runs. `OPENBAO_HOST_CIDR_<HOST>`
wins. Otherwise the script runs `tailscale ip -4 <name>`, where `<name>` is
`OPENBAO_TAILNET_NAME_<HOST>` if set, or the host name. Anything but one
address in 100.64.0.0/10 is refused. The binding is checked against the
caller's tailnet address, which Serve passes on, so every host logs in through
`https://<homelab tailnet name>:8200`. That includes the homelab itself: on
`127.0.0.1:8200` its own credential is refused.

**Set up or converge** (on the lab; it is idempotent, and SecretIDs survive):

```sh
ssh homelab openbao-hosts converge            # every host; prints each role and /32
ssh homelab openbao-hosts status
```

**Rotate** (from the workstation that holds the admin key):

```sh
just bao-rotate devbox     # mint on the lab -> sops set -> read back -> prune the old
git add secrets/ && git commit -m 'secrets: rotate devbox' && git push  # a first rotate creates a new file; push before switching
ssh devbox 'cd ~/dotfiles && git pull --ff-only && just switch'  # the host receives the new value at activation
```

`bao-rotate` prints the path, the byte count and a sha256 prefix, never a
value. If the sops write fails, nothing is pruned and the old SecretID keeps
working. The first rotate for a host creates its file, but only once its
`.sops.yaml` rule exists. `just secrets-check` fails when a rule has no file,
and when a file has no rule, so commit the rule and the file together. When a
host's tailnet IP changes: run `converge`, then `bao-rotate`.

## Reading a secret: `bao-exec`

`bao-exec PATH -- COMMAND` logs in with the host's access file and reads
`secret/data/PATH`. It exports that entry's keys into COMMAND's environment
alone, then execs COMMAND. The package is `nix/packages/bao-exec`, and it is in
every profile.

| | |
| --- | --- |
| Address | `BAO_EXEC_ADDR`, else `BAO_ADDR`. With neither set, it refuses to run. The Nix wrappers set `BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200` (`nix/lib/bao-exec.nix`) on every host, the lab included: the host roles are bound to the tailnet /32 that Serve forwards. `BAO_EXEC_ADDR` is stripped from the child, so the session's `BAO_ADDR` reaches the child unchanged. |
| Access file | `BAO_EXEC_CREDENTIAL_FILE`, default `~/.config/sops-nix/secrets/openbao-approle.json` (`{"role_id","secret_id"}`, above). |
| Child | Gets only the entry's keys, which must be valid identifiers that are not reserved (`PATH`, `LD_*`, `BAO_*`, `VAULT_*`, …). `BAO_TOKEN`, `VAULT_TOKEN` and `BAO_EXEC_*` are removed. The login body and the token travel as files in a 0700 `mktemp -d` dir, removed before exec. |
| Failure | Exits non-zero with `bao-exec: <address>: <cause>; not running <command>`, within 10 s, and never runs the command. The codes are 64 usage, 65 no access file, 66 malformed access file, 69 unreachable (including a 502 from Serve when OpenBao is stopped), 70 sealed, 71 login denied, 72 read denied (403), 73 not found (404), 74 empty entry, 75 bad key or value, 76 unexpected answer, and 77 no temp dir. |
| Units | `(import nix/lib/bao-exec.nix { inherit lib pkgs; }).service { path; command; }` gives `ExecStart = bao-exec PATH -- COMMAND`, `Restart=on-failure`, `RestartSec=10`, and a start limit (300 s / 40) that a 10 s retry loop never reaches, so a unit keeps retrying through an outage. |
| Shared paths | A host reads its own `host/<name>/*` tree. Any other path is an exact grant in `nix/services/openbao-host-shared.json`, rendered into `host-<name>` and loaded by `openbao-hosts converge`. Today the only grant is homelab's `shared/opengateway`, the key Pi's wrapper reads. |

The offline proof is `scripts/test-bao-exec.sh` (`docs/ci-tests/bao-exec.md`).

## Open items

Recorded here because they are the operator's, not the code's:

1. **Four plaintext env files are not migrated.** On the homelab,
   `pi-browserbase.env`, `pi-google-workspace.env`, `pi-slack-mcp.env` and
   `pi-stt-client.env` still sit under `~/.config` as plaintext. `just
   secrets-import NAME=PATH` moves one into `secrets/homelab.yaml` (one key per
   file, named after it, decrypt-back verified); the unit, its
   `EnvironmentFile` and its `sops.secrets` entry then follow. `secrets-import`
   prints the path, byte count and sha256 of a value and never the value.
2. **Two credentials are read by path, not by environment.** `pi-stt-tokens`
   and `pi-semianalysis-cookie` are opened by name from inside the daemons, so
   migrating them needs a script change, not an `EnvironmentFile` line. The
   semianalysis 403 in its journal is that stale cookie.
3. **The old push deploy's file half failed on the homelab** (exit 6: no
   `profile` package in the lab's checkout, and `git` missing from the
   non-interactive ssh PATH). That push path is gone (local-switch S04): the
   homelab now runs `just switch` in its own checkout, and stow stays with
   `install.sh`.
4. **The admin key has no backup.** `age1pnuq…` exists once, at
   `~/.config/sops/age/keys.txt` on this Mac. Put it in 1Password before the
   next rotation.
