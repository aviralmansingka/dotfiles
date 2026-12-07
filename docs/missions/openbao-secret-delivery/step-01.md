# S01 — Publish OpenBao on the tailnet, locked down

Mission: `dotfiles/openbao-secret-delivery`. Status: offline half done, merged in #629.
Live items (1)–(6) are **pending owner**. At C01 the commander decided that applying the grant
stays with the owner, written against `tag:aws-host`, and must happen before the
`openbao-serve` deploy. The runbook below was updated to match in the S02 PR.

Verdict on the forwarded address: **GO.** It is reliable, so no TLS listener on the tailnet IP
is needed. The source evidence is below.

## Changes

| File | Change |
|---|---|
| `nix/services/openbao.nix` | `127.0.0.1:8200` (cluster 8201) stays the **local** listener, with no forwarded-for settings. Every client on the host stays on it: `BAO_ADDR`, `openbao-unseal`, `openbao-snapshot`, `openbao-agents`, `openbao-fleet-token`, and the fleet provisioner (`openbao.address: http://127.0.0.1:8200`). A new **forwarded** listener `127.0.0.1:8210` (cluster 8211) carries `tls_disable`, `x_forwarded_for_authorized_addrs = "127.0.0.1"`, `x_forwarded_for_reject_not_present = true` and `x_forwarded_for_reject_not_authorized = true`; `hop_skips` stays at its default of 0. A new user oneshot `openbao-serve.service`, ordered after `openbao.service`, runs `tailscale wait`, then `tailscale serve --bg --https=8200 http://127.0.0.1:8210`. On stop it runs `tailscale serve --https=8200 off`. `api_addr` stays `http://127.0.0.1:8200`: there is a single node, so there are no redirects, and remote clients set their own `BAO_ADDR`. The stale "TLS is OFF" comment is rewritten: TLS now ends at the tailnet certificate in tailscaled, and the only plaintext hop is loopback. |
| `scripts/test-openbao-listeners.py` | New offline suite. It evaluates the homelab Home Manager config and asserts four things: every listener is on 127.0.0.1; exactly one listener has the forwarded-for lockdown, and it is the one Serve targets; 8200 has no forwarded-for settings; unseal, snapshot, the session `BAO_ADDR` and `api_addr` all point at 8200. |
| `docs/ci-tests/openbao-listeners.md`, `docs/ci-tests/README.md` | The suite's `/simple` doc and its index entry. |
| `docs/secrets.md` | New short section, "OpenBao on the tailnet": the listener table, the Serve mapping, the evidence, the prerequisites and a restart note. |

**Deploy note:** SIGHUP does not bind new listeners. OpenBao's `SighupCh` handler only reloads
config and audit. After the switch, run `systemctl --user restart openbao openbao-unseal`. The
restart re-seals the node, which is why the unseal unit is restarted in the same command.

## Evidence that the forwarded address is reliable

- **tailscale.** nixpkgs pins 1.104.4; the behaviour is the same back to v1.50.0.
  - In `ipn/ipnlocal/serve.go`, `reverseProxy.ServeHTTP` uses `httputil.ReverseProxy{Rewrite: …}`. Its `addProxyForwardedHeaders` runs `r.Out.Header.Set("X-Forwarded-For", c.SrcAddr.Addr().String())`, where `SrcAddr` is the connection's tailnet source (`tcpHandlerForServe`).
  - **Go `net/http/httputil`.** When `Rewrite` is set, `ServeHTTP` deletes the client-supplied `X-Forwarded-For` before calling it. The append path exists only for `Director`.
  - The upstream therefore gets exactly one value, the caller's tailnet IP, and a client cannot spoof it.
- **OpenBao 2.7.2.**
  - In `internal/http/handler.go`, `wrapForwardedForHandler` rejects a request with no header, and a peer that is not authorized. Otherwise it uses `acc[len(acc)-1-hopSkips]` as `r.RemoteAddr`.
  - In `internal/http/logical.go`, `getConnection` copies that into `request.remote_address` in the audit log.
- **Run for real** with a scratch OpenBao 2.7.2 and the rendered HCL. In front of it was a Go proxy that copies Serve's `Rewrite`, with source 100.101.102.103:
  - Through the proxy, the client sent `X-Forwarded-For: 6.6.6.6`. Result: 200, and the audit `remote_address` was `100.101.102.103`.
  - Straight to 8210 with no header: 400 `missing x-forwarded-for header…`.
  - Straight to 8200: 200, and the audit shows `127.0.0.1`.
  - After a restart (sealed), `openbao-unseal.sh` with `BAO_ADDR` taken from the evaluated unit exited 0. `openbao-snapshot.sh` exited 0 and wrote a `.snapshot.age`.
  - Listening sockets: 127.0.0.1:8200, 8201, 8210 and 8211 only.

## Checks

All commands run from the repo root.

| Command | Exit | Tail |
|---|---|---|
| `STRICT=1 python3 scripts/test-openbao-listeners.py`, with `OPENBAO_TEST_NIX_FLAGS` pointing the flake inputs at local store copies | 0 | `passed 18, failed 0 (11.1 s)` |
| `python3 scripts/test-openbao-listeners.py`, without the inputs available offline | 0 | `SKIP openbao-listeners: the flake does not evaluate offline` |
| `python3 scripts/test-sops-secrets.py` | 0 | `4 check(s) passed, 0 skipped` |
| the push-deploy script's offline suite (since removed by local-switch S04) | 0 | 55 passed |
| `scripts/test-service-units.py` | 0 | — |
| `nix build` of the rendered unit files | 0 | — |
| `bao server` with the rendered HCL | started | Listener 2 shows `x_forwarded_for_authorized_addrs: "[127.0.0.1]"`, `reject_not_present: true`, `reject_not_authorized: true`, `hop_skips: "0"` |

The suite needs the flake inputs. CI has no Nix, so in CI it SKIPs (exit 0), and with `STRICT=1`
it fails if the inputs are missing. It is a local gate, as its doc says.

Pre-existing failures, unrelated to this step: `test-repo-parity.py` and `test-repo-config.py`
fail the same way on HEAD (the README stow table, and awscli/terraform missing from the Brewfile).

### Deliberate-break proofs

Each break was reverted afterwards, and the re-run was green.

| Break | Exit | Message |
|---|---|---|
| forwarded listener set to `0.0.0.0:8210` | 1 | `FAIL loopback only: listener address = '0.0.0.0:8210' is not 127.0.0.1` |
| `x_forwarded_for_reject_not_present` removed | 1 | `FAIL forwarded lockdown: x_forwarded_for_reject_not_present = None, want True` |
| unseal and snapshot `BAO_ADDR` set to 8210 | 1 | two FAILs: `…is the forwarded listener; it sends no X-Forwarded-For and would get 400` |
| Serve target set to 8200 | 1 | `FAIL serve target: … 'http://127.0.0.1:8200', want http://127.0.0.1:8210` |

## Drafted Tailscale ACL grant (C01, for the owner to apply)

```hujson
"tagOwners": {
  "tag:workstation": ["autogroup:admin"],
  // tag:aws-host already exists: the provisioner enrolls fleet hosts with it
  // (ops/provision/internal/domain/enrollment.go, ApprovedTailnetTag).
},
"hosts": {
  // PLACEHOLDER: `tailscale ip -4` on the homelab
  "homelab":   "100.HOMELAB.IP.X",
  // PLACEHOLDER: the owner's Mac (`tailscale ip -4` on it). An IP, not the owner's
  // login, so the owner's other untagged devices stay out (needed for check 5).
  "owner-mac": "100.OWNER.MAC.X",
},
"grants": [
  // OpenBao through tailscale serve: only workstations, the fleet (tag:aws-host) and the owner's Mac.
  {"src": ["tag:workstation", "tag:aws-host", "owner-mac"], "dst": ["homelab"], "ip": ["tcp:8200"]},
  // OPTIONAL, to keep ssh and deploys to the lab working. tag:aws-host is deliberately
  // absent: it may reach nothing on homelab except 8200.
  // {"src": ["tag:workstation", "owner-mac"], "dst": ["homelab"], "ip": ["tcp:22"]},
],
```

Before applying it, the owner must check these:

- **The grant is written against `tag:aws-host`**, the tag fleet hosts carry today, as the commander decided at C01. It plays the role the mission calls `tag:fleet`. Renaming it to `tag:fleet` later is optional, and would need a change to the provisioner's `ApprovedTailnetTag` and both rules.
- **The devbox must carry `tag:workstation`**, or check (2) fails.
- **Grants only ever allow.** Remove the default allow-all grant (or the legacy `acls` accept-all), and any `autogroup:member → *`, `* → homelab` or `tag:aws-host → *` rule. Otherwise checks (5) and (6) cannot pass.
- **Tailscale SSH** to the lab still needs a network grant to port 22. Use the optional rule above.

## Live verification — pending owner

Hostname used below: `H=homelab.tail1b3b66.ts.net`. The tailnet suffix comes from `artifacts/005/step-04.md`.

**FIRST, before anything else: apply the grant (C01) BEFORE deploying the homelab generation that starts `openbao-serve`.** That means: tag the devbox `tag:workstation`, remove the allow-all grant, and fill in the `homelab` and `owner-mac` IPs. Until the grant is applied, the forwarded port 8200 is open to the whole tailnet.

**Prerequisites:**
- In the admin console, enable MagicDNS and HTTPS certificates.
- On the lab: `sudo tailscale set --operator=avirus`.
- Confirm the lab's tailscale has the `wait` subcommand (`tailscale wait --help`). If it does not, the serve unit fails and keeps restarting.
- Deploy the homelab profile, then on the lab:
  - `systemctl --user restart openbao openbao-unseal`
  - `systemctl --user start openbao-serve`
  - `tailscale serve status` → `https://homelab.tail1b3b66.ts.net:8200 (tailnet only)`, with `|-- / proxy http://127.0.0.1:8210`

**(1) Homelab: OpenBao on loopback only.**
- `ss -ltnp '( sport = :8200 or sport = :8201 or sport = :8210 or sport = :8211 )'; echo exit=$?` → four rows, all `127.0.0.1`, process `bao`, exit 0.
- `ss -ltnp | grep '"bao"' | grep -v ' 127\.0\.0\.1:'; echo exit=$?` → no output, exit 1.

**(2) Devbox: status over HTTPS.**
- `BAO_ADDR=https://$H:8200 bao status; echo exit=$?` → `Sealed false`, exit 0.

**(3) The audit log records devbox's tailnet IP.** `bao status` calls `sys/seal-status`, which never reaches the audit log, so use an audited call instead:
- On the devbox: `tailscale ip -4` (note it as `DEVBOX_IP`), then `BAO_ADDR=https://$H:8200 BAO_TOKEN=not-a-token bao token lookup; echo exit=$?` → `permission denied`, exit 2.
- On the homelab: `jq -c 'select(.request.path=="auth/token/lookup-self") | {time, ra: .request.remote_address}' ~/.local/state/openbao/audit.log | tail -2` → `ra` equals `DEVBOX_IP`, not `127.0.0.1`.

**(4) Homelab: after a restart, unseal and snapshot still work through the local listener.**
- `systemctl --user restart openbao openbao-unseal; systemctl --user is-active openbao openbao-unseal; bao status -field=sealed` → `active`, `active`, `false`.
- `journalctl --user -u openbao-unseal -n 5 --no-pager` → `openbao-unseal: unsealed http://127.0.0.1:8200`.
- `systemctl --user start openbao-snapshot.service; echo exit=$?` → exit 0, and the journal shows `wrote …snapshot.age`.

**(5) After C01: an untagged node is refused.** From an untagged device that is not the owner's Mac:
- `curl -m 10 https://$H:8200/v1/sys/health; echo exit=$?` → exit 28 (a timeout).

**(6) After C01: a fleet node (`tag:aws-host`) cannot reach port 22.** From a `tag:aws-host` node:
- `nc -vz -w 5 $H 22; echo exit=$?` → exit ≠ 0.
- Contrast: `curl -sS https://$H:8200/v1/sys/health | jq .sealed` → `false`.

## Notes

- **Local trust.** A local process on the lab could send a fake header to 8210. That gives it nothing it lacks on 8200 already.
- **Missing doc sections.** `docs/secrets.md` has no sections named "OpenBao preflight — lab facts", "Runbook 5" or "Unattended unseal", although `openbao.nix` refers to them. They are left for a later docs pass.
- **Possible regression, outside this mission.** The tracked symlink `agents/.agents/skills/terminal-browser` points into `/opt/homebrew/Caskroom` (auto-commit 80cb48e4). Because of it, the full homelab `activationPackage` does not evaluate on HEAD.
