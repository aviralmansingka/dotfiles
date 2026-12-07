#!/usr/bin/env python3
# Paths: nix/services/default.nix nix/services/homelab.nix nix/services/fleet-provision.nix nix/lib/bao-exec.nix nix/packages/pi/default.nix nix/modules/linux/pi.nix nix/modules/control-plane/default.nix flake.nix flake.lock scripts/test-bao-units.py docs/ci-tests/bao-units.md
"""bao-units suite — every homelab consumer migrated in S04 of mission
openbao-secret-delivery reads its secret through bao-exec, not through sops-nix.

What it locks, all read from one `nix eval` of the homelab Home Manager
configuration (`.#homeConfigurations.homelab`, the fleet provisioning stack
forced on through `extendModules`), never from module source text:

  1. each migrated unit's ExecStart is `<bao-exec>/bin/bao-exec PATH -- ...`,
     one layer per KV path it needs, the unit's own path innermost, with the
     bao-exec store path of this profile and nothing else in front;
  2. no migrated unit has an EnvironmentFile or ExecStartPre at all, and no unit
     in the profile has an EnvironmentFile under ~/.config/sops-nix/secrets/;
  3. each migrated unit has Restart=on-failure, a RestartSec, the helper's
     start limits (a 10 s retry loop never reaches them) and BAO_EXEC_ADDR;
  4. Pi's wrapper nests the MCP OAuth path outside shared/opengateway, and no
     zsh startup text sources a sops-deployed pi-* file;
  5. the homelab still starts the migrated daemons: the three pi-* units are
     WantedBy default.target (the control-plane layer's switch), and
     semianalysis-sync's timer is WantedBy timers.target.

Offline: `--offline`, nothing is built. It needs `nix` and the flake's locked
inputs in the store. Rex follows the rule of scripts/nix-profile-dump:
FLEET_REX_STUB=1 always uses tests/stubs/rex, FLEET_REX_STUB=0 never does, and
unset uses the locked rex when it is in the store, else the stub. Dual mode:
when nix or the inputs are missing the suite SKIPs (exit 0); under STRICT=1 it
FAILs.

    python3 scripts/test-bao-units.py

See docs/ci-tests/bao-units.md.
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import time

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
STRICT = os.environ.get("STRICT") == "1"
H = "homelab"

# unit -> its KV paths, outermost first; the last one is the unit's own.
MIGRATED = {
    "pi-stt-worker": [f"host/{H}/pi-stt-tokens", f"host/{H}/pi-stt-worker"],
    "pi-telegram": [f"host/{H}/pi-stt-client", f"host/{H}/pi-telegram"],
    "pi-whatsapp": [f"host/{H}/pi-whatsapp"],
    "semianalysis-sync": [f"host/{H}/pi-semianalysis-cookie"],
    "fleet-provision-postgres": [f"host/{H}/fleet-provision-postgres"],
    "fleet-provision-temporal-schema": [f"host/{H}/fleet-provision-temporal"],
    "fleet-provision-temporal": [f"host/{H}/fleet-provision-temporal"],
}
# The migrated daemons the homelab starts at login: the control-plane layer's
# switch (fleet.controlPlane.piDaemons.enable) adds their WantedBy.
# semianalysis-sync is a oneshot its timer starts (nix/services/homelab.nix).
STARTED = ["pi-stt-worker", "pi-telegram", "pi-whatsapp"]
PI_LAYERS = [f"host/{H}/pi-mcp-oauth", "shared/opengateway"]
ADDR = "BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200"

PASS = 0
FAIL = 0
START = time.perf_counter()


def ok(name: str, why: str = "") -> None:
    global PASS
    PASS += 1
    print(f"PASS {name}{': ' + why if why else ''}")


def bad(name: str, why: str) -> None:
    global FAIL
    FAIL += 1
    print(f"FAIL {name}: {why}")


def check(name: str, cond: bool, why: str) -> None:
    if cond:
        ok(name)
    else:
        bad(name, why)


def skip(why: str) -> None:
    if STRICT:
        print(f"FAIL setup: {why} (STRICT=1)")
        sys.exit(1)
    print(f"SKIP bao-units: {why}")
    sys.exit(0)


def find(tool: str) -> str | None:
    found = shutil.which(tool)
    if found:
        return found
    fallback = f"/nix/var/nix/profiles/default/bin/{tool}"
    return fallback if os.access(fallback, os.X_OK) else None


def rex_flags() -> list[str]:
    stub = ["--override-input", "rex", f"path:{REPO}/tests/stubs/rex"]
    choice = os.environ.get("FLEET_REX_STUB")
    if choice == "1":
        return stub
    if choice == "0":
        return []
    store = find("nix-store")
    try:
        nar = json.load(open(os.path.join(REPO, "flake.lock")))["nodes"]["rex"]["locked"]["narHash"]
        path = subprocess.run([store, "--print-fixed-path", "--recursive", "sha256", nar, "source"],
                              capture_output=True, text=True, check=True).stdout.strip()
        valid = subprocess.run([store, "--check-validity", path], capture_output=True).returncode == 0
    except Exception:  # noqa: BLE001
        valid = False
    return [] if valid else stub


APPLY = """h:
let
  lib = h.pkgs.lib;
  c = (h.extendModules {
    modules = [ { fleet.services.fleetProvision.enable = lib.mkForce true; } ];
  }).config;
  units = c.systemd.user.services;
  pick = name: let u = units.${name} or null; in
    if u == null then null else {
      execStart = u.Service.ExecStart or null;
      execStartPre = u.Service.ExecStartPre or null;
      environmentFile = u.Service.EnvironmentFile or null;
      environment = u.Service.Environment or [ ];
      restart = u.Service.Restart or null;
      restartSec = u.Service.RestartSec or null;
      limitInterval = u.Unit.StartLimitIntervalSec or null;
      limitBurst = u.Unit.StartLimitBurst or null;
      wantedBy = u.Install.WantedBy or [ ];
    };
  pkgNamed = n: builtins.head (builtins.filter (p: (p.pname or (p.name or "")) == n) c.home.packages);
in {
  migrated = lib.genAttrs (builtins.fromJSON ''@NAMES@'') pick;
  semianalysisTimer = (c.systemd.user.timers.semianalysis-sync or { }).Install.WantedBy or [ ];
  envFiles = lib.mapAttrs (_: u: u.Service.EnvironmentFile or null) units;
  baoExec = "${pkgNamed "bao-exec"}";
  piInstall = (pkgNamed "pi-coding-agent").installPhase;
  zsh = lib.concatStringsSep "\\n" [
    (c.programs.zsh.envExtra or "")
    (c.programs.zsh.initContent or "")
    (c.programs.zsh.profileExtra or "")
    (c.programs.zsh.loginExtra or "")
  ];
}"""


def as_list(value) -> list:
    if value is None:
        return []
    return value if isinstance(value, list) else [value]


def layers(exec_start: str, bao: str) -> tuple[list[str], str] | None:
    """Split `B P1 -- B P2 -- CMD` into ([P1, P2], CMD); None if it is not that shape."""
    words = exec_start.split(" ")
    paths = []
    while len(words) >= 3 and words[0] == bao and words[2] == "--":
        paths.append(words[1])
        words = words[3:]
    if not paths or not words:
        return None
    return paths, " ".join(words)


def main() -> int:
    nix = find("nix")
    if nix is None or find("nix-store") is None:
        skip("nix is not installed")
    expr = APPLY.replace("@NAMES@", json.dumps(sorted(MIGRATED)))
    cmd = [nix, "--extra-experimental-features", "nix-command flakes", "eval", "--offline",
           "--no-write-lock-file", *rex_flags(), "--json", f"{REPO}#homeConfigurations.homelab",
           "--apply", expr]
    got = subprocess.run(cmd, capture_output=True, text=True, timeout=110)
    if got.returncode != 0:
        probe = subprocess.run(cmd[:-1] + ["h: h.config.home.username"], capture_output=True,
                               text=True, timeout=110)
        if probe.returncode != 0:
            tail = (probe.stderr.strip().splitlines() or ["no output"])[-1][:200]
            skip(f"the flake does not evaluate offline (inputs not in the store?): {tail}")
        bad("evaluate", got.stderr.strip()[-800:])
        return 1
    data = json.loads(got.stdout)
    bao = data["baoExec"] + "/bin/bao-exec"

    for name, want in MIGRATED.items():
        unit = data["migrated"].get(name)
        if unit is None:
            bad(name, "the unit is not in the profile")
            continue
        starts = as_list(unit["execStart"])
        split = layers(starts[0], bao) if len(starts) == 1 else None
        check(f"{name}: ExecStart starts with this profile's bao-exec",
              split is not None, f"ExecStart is {starts!r}, want {bao} PATH -- ...")
        if split is not None:
            check(f"{name}: reads {' then '.join(want)}, its own path innermost",
                  split[0] == want, f"layers {split[0]}")
            check(f"{name}: the command after the last layer is not another bao-exec",
                  "bao-exec" not in split[1].split(" ")[0], split[1])
        check(f"{name}: no EnvironmentFile", unit["environmentFile"] is None,
              f"EnvironmentFile = {unit['environmentFile']!r}")
        check(f"{name}: no ExecStartPre (one start is one bao-exec run)",
              unit["execStartPre"] is None, f"ExecStartPre = {unit['execStartPre']!r}")
        check(f"{name}: Restart=on-failure with a RestartSec",
              unit["restart"] == "on-failure" and unit["restartSec"] not in (None, 0, "0"),
              f"Restart={unit['restart']!r} RestartSec={unit['restartSec']!r}")
        interval, burst, sec = unit["limitInterval"], unit["limitBurst"], unit["restartSec"]
        try:
            limits_ok = burst > int(interval) / int(sec) + 1
        except (TypeError, ValueError, ZeroDivisionError):
            limits_ok = False
        check(f"{name}: the start limit never stops the retry loop", limits_ok,
              f"StartLimitIntervalSec={interval!r} StartLimitBurst={burst!r} RestartSec={sec!r}")
        check(f"{name}: BAO_EXEC_ADDR is the Serve name", ADDR in unit["environment"],
              f"Environment = {unit['environment']!r}")
        if name in STARTED:
            check(f"{name}: WantedBy default.target on the homelab",
                  "default.target" in as_list(unit["wantedBy"]),
                  f"WantedBy = {unit['wantedBy']!r}")

    check("semianalysis-sync: its timer is WantedBy timers.target on the homelab",
          "timers.target" in as_list(data["semianalysisTimer"]),
          f"WantedBy = {data['semianalysisTimer']!r}")

    sops_env = {u: f for u, f in data["envFiles"].items()
                if f and "sops-nix/secrets" in " ".join(as_list(f))}
    check("no unit in the profile has an EnvironmentFile under sops-nix",
          not sops_env, f"{sops_env}")

    pi = data["piInstall"]
    nested = (f"makeWrapper {bao} $out/bin/pi" in pi
              and f"--add-flags {PI_LAYERS[0]}" in pi
              and f"--add-flags {bao} --add-flags {PI_LAYERS[1]} --add-flags --" in pi)
    check("pi: the wrapper nests bao-exec host/homelab/pi-mcp-oauth -- bao-exec shared/opengateway -- node",
          nested, pi[-600:])
    check("pi: BAO_EXEC_ADDR is set once, on the outer layer",
          pi.count("--set BAO_EXEC_ADDR") == 1, pi[-600:])
    check("zsh: no startup file sources a sops-deployed pi-* file",
          "sops-nix/secrets/pi-" not in data["zsh"], "zsh text mentions sops-nix/secrets/pi-")

    ms = (time.perf_counter() - START) * 1000
    print(f"\nbao-units: {PASS} passed, {FAIL} failed ({ms:.0f} ms)")
    return 1 if FAIL else 0


if __name__ == "__main__":
    sys.exit(main())
