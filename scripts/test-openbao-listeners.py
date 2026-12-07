#!/usr/bin/env python3
# Paths: nix/services/openbao.nix nix/modules/control-plane/default.nix nix/hosts/homelab.nix nix/lib/fleet.nix flake.nix flake.lock scripts/test-openbao-listeners.py
"""openbao-listeners suite — the homelab's rendered OpenBao config keeps every
listener on loopback, and exactly one of them trusts X-Forwarded-For: the one
`tailscale serve` forwards to.

What it locks, all read from one `nix eval` of the homelab Home Manager
configuration (`.#homeConfigurations.homelab`), never from module source text:

  1. every `listener "tcp"` in the rendered openbao.hcl binds 127.0.0.1, and so
     does every cluster_address;
  2. exactly one listener carries x_forwarded_for_* settings, and they are the
     locked-down set: authorized_addrs "127.0.0.1", reject_not_present true,
     reject_not_authorized true, hop_skips unset or 0;
  3. openbao-serve.service publishes HTTPS port 8200 and targets exactly that
     listener, and is ordered after openbao.service;
  4. the clients with no forwarded header — the session BAO_ADDR, the unseal
     oneshot, the server's unseal ExecStartPost, the snapshot timer — and
     api_addr all point at a listener with no x_forwarded_for_* settings, never
     at the forwarded one;
  5. every server start unseals (S06): openbao.service has an ExecStartPost
     that starts with `-` and runs the same unseal script, with the same
     OPENBAO_INIT_FILE, as the boot oneshot; the listener wait
     (OPENBAO_UNSEAL_WAIT) is set and at most 30 s in both; the server's
     TimeoutStartSec exceeds it; no share or token rides in either environment;
     and the oneshot is still installed in default.target.

Offline: the evaluation runs with `--offline` and builds nothing (the HCL is the
file's `text`, the serve mapping is the unit's Environment). It needs `nix` and
the flake's locked inputs already in the store. Dual mode: when either is
missing the suite SKIPs (exit 0); under STRICT=1 it FAILs. Extra nix flags (for
example `--override-input nixpkgs path:/…`) come from OPENBAO_TEST_NIX_FLAGS.

    python3 scripts/test-openbao-listeners.py

See docs/ci-tests/openbao-listeners.md.
"""

from __future__ import annotations

import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import time

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
STRICT = os.environ.get("STRICT") == "1"
ATTR = "homeConfigurations.homelab"
SERVE_PORT = "8200"
MAX_UNSEAL_WAIT = 30
# The only variables the unseal step may receive. Anything else — a share, a
# root token, BAO_TOKEN — fails check 5.
UNSEAL_VARS = {"PATH", "BAO_ADDR", "OPENBAO_INIT_FILE", "OPENBAO_UNSEAL_WAIT"}

PASS = 0
FAIL = 0
START = time.perf_counter()


def ok(name: str, why: str) -> None:
    global PASS
    PASS += 1
    print(f"PASS {name}: {why}")


def bad(name: str, why: str) -> None:
    global FAIL
    FAIL += 1
    print(f"FAIL {name}: {why}")


def skip(why: str) -> None:
    if STRICT:
        print(f"FAIL setup: {why} (STRICT=1)")
        sys.exit(1)
    print(f"SKIP openbao-listeners: {why}")
    sys.exit(0)


def find_nix() -> str | None:
    found = shutil.which("nix")
    if found:
        return found
    fallback = "/nix/var/nix/profiles/default/bin/nix"
    return fallback if os.access(fallback, os.X_OK) else None


def nix_eval(nix: str, apply: str) -> subprocess.CompletedProcess:
    extra = shlex.split(os.environ.get("OPENBAO_TEST_NIX_FLAGS", ""))
    cmd = [
        nix,
        "--extra-experimental-features",
        "nix-command flakes",
        "eval",
        "--offline",
        "--no-write-lock-file",
        *extra,
        "--json",
        f"{REPO}#{ATTR}.config",
        "--apply",
        apply,
    ]
    return subprocess.run(cmd, capture_output=True, text=True, timeout=110)


# ------------------------------------------------------------------ HCL parse

VALUE = re.compile(r'^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.+?)\s*$')


def strip_comments(text: str) -> str:
    return "\n".join(line for line in text.splitlines() if not line.lstrip().startswith("#"))


def scalar(raw: str):
    if raw.startswith('"') and raw.endswith('"'):
        return raw[1:-1]
    if raw in ("true", "false"):
        return raw == "true"
    if re.fullmatch(r"-?\d+", raw):
        return int(raw)
    return raw


def top_level_scalars(text: str) -> dict:
    out = {}
    depth = 0
    for line in strip_comments(text).splitlines():
        if depth == 0:
            m = VALUE.match(line)
            if m:
                out[m.group(1)] = scalar(m.group(2))
        depth += line.count("{") - line.count("}")
    return out


def listeners(text: str) -> list[dict]:
    """Every `listener "tcp" { … }` block as {key: value}."""
    blocks = []
    lines = strip_comments(text).splitlines()
    i = 0
    while i < len(lines):
        if re.match(r'^\s*listener\s+"tcp"\s*\{\s*$', lines[i]):
            depth, body = 1, {}
            i += 1
            while i < len(lines) and depth > 0:
                line = lines[i]
                if depth == 1:
                    m = VALUE.match(line)
                    if m:
                        body[m.group(1)] = scalar(m.group(2))
                depth += line.count("{") - line.count("}")
                i += 1
            blocks.append(body)
        else:
            i += 1
    return blocks


def host(address: str) -> str:
    return address.rsplit(":", 1)[0]


def env_value(env: list[str], key: str) -> str | None:
    for item in env:
        if item.startswith(key + "="):
            return item[len(key) + 1 :]
    return None


# ---------------------------------------------------------------------- main


def check_unseal_on_start(data: dict, plain_urls: set) -> None:
    oneshot = as_list(data["unsealExecStart"])
    oneshot_cmd = shlex.split(oneshot[0]) if len(oneshot) == 1 else []
    oneshot_env = {k: v for k, _, v in (e.partition("=") for e in data["unsealEnv"])}

    # The boot oneshot is still there.
    if "default.target" in data["unsealWantedBy"] and data["unsealType"] == "oneshot":
        ok("unseal oneshot", "openbao-unseal.service is a oneshot in default.target")
    else:
        bad("unseal oneshot", f"Type = {data['unsealType']!r}, WantedBy = {data['unsealWantedBy']!r}; want oneshot in default.target")
    if not any(w.endswith("/bin/openbao-unseal") for w in oneshot_cmd):
        bad("unseal oneshot", f"ExecStart {oneshot!r} does not run openbao-unseal")

    posts = as_list(data["serverExecStartPost"])
    unseal_posts = [p for p in posts if "/bin/openbao-unseal" in p]
    if len(unseal_posts) != 1:
        bad("unseal on start", f"openbao.service ExecStartPost = {posts!r}; want exactly one that runs openbao-unseal")
        return
    line = unseal_posts[0]
    ignore, env, argv = parse_env_call(line)
    if ignore:
        ok("unseal on start", "openbao.service ExecStartPost runs openbao-unseal with a leading '-' (a failure never fails the server)")
    else:
        bad("unseal on start", f"ExecStartPost {line!r} has no leading '-': an unseal failure would fail the server start")

    if argv == oneshot_cmd:
        ok("same script", f"ExecStartPost and the oneshot run the same command ({' '.join(argv)[-60:]})")
    else:
        bad("same script", f"ExecStartPost runs {argv!r}, the oneshot {oneshot_cmd!r}")

    for key in ("BAO_ADDR", "OPENBAO_INIT_FILE", "OPENBAO_UNSEAL_WAIT"):
        if key not in env:
            bad("unseal env", f"ExecStartPost sets no {key}")
        elif env[key] != oneshot_env.get(key):
            bad("unseal env", f"ExecStartPost {key} = {env[key]!r}, the oneshot's = {oneshot_env.get(key)!r}")
        else:
            ok("unseal env", f"{key} matches the oneshot's")
    addr = env.get("BAO_ADDR")
    if addr not in plain_urls or not str(addr).startswith("http://127.0.0.1:8200"):
        bad("unseal local listener", f"ExecStartPost BAO_ADDR = {addr!r}; want the local listener http://127.0.0.1:8200")
    else:
        ok("unseal local listener", f"ExecStartPost BAO_ADDR = {addr}")

    # Only paths and numbers: nothing else, and no share or token, in either
    # environment.
    for name, keys in (
        ("ExecStartPost env", set(env)),
        ("openbao-unseal Environment", set(oneshot_env)),
        ("openbao Environment", {e.partition("=")[0] for e in data["serverEnv"]}),
    ):
        extra = keys - UNSEAL_VARS
        if extra:
            bad("no secret in env", f"{name} carries {sorted(extra)}; only {sorted(UNSEAL_VARS)} are allowed")
        else:
            ok("no secret in env", f"{name} carries only {sorted(keys)}")

    wait = None
    for name, src in (("ExecStartPost", env), ("openbao-unseal", oneshot_env)):
        raw = src.get("OPENBAO_UNSEAL_WAIT")
        try:
            value = int(raw)
        except (TypeError, ValueError):
            bad("unseal wait", f"{name} OPENBAO_UNSEAL_WAIT = {raw!r} is not a number of seconds")
            continue
        if 0 < value <= MAX_UNSEAL_WAIT:
            ok("unseal wait", f"{name} waits at most {value} s (limit {MAX_UNSEAL_WAIT})")
        else:
            bad("unseal wait", f"{name} OPENBAO_UNSEAL_WAIT = {value}; want 1..{MAX_UNSEAL_WAIT}")
        wait = max(wait or 0, value)

    timeout = seconds(data["serverTimeoutStartSec"])
    if timeout is None:
        bad("start timeout", f"openbao.service TimeoutStartSec = {data['serverTimeoutStartSec']!r}; set it above the unseal wait")
    elif wait is not None and timeout <= wait:
        bad("start timeout", f"TimeoutStartSec {timeout:g} s does not exceed the unseal wait {wait} s")
    else:
        ok("start timeout", f"TimeoutStartSec {timeout:g} s exceeds the unseal wait {wait} s")


APPLY = """c: {
  hcl = c.xdg.configFile."openbao/openbao.hcl".text;
  sessionBaoAddr = c.home.sessionVariables.BAO_ADDR;
  unsealEnv = c.systemd.user.services.openbao-unseal.Service.Environment;
  snapshotEnv = c.systemd.user.services.openbao-snapshot.Service.Environment;
  serveEnv = c.systemd.user.services.openbao-serve.Service.Environment;
  serveExecStart = c.systemd.user.services.openbao-serve.Service.ExecStart;
  serveAfter = c.systemd.user.services.openbao-serve.Unit.After;
  unsealExecStart = c.systemd.user.services.openbao-unseal.Service.ExecStart;
  unsealWantedBy = c.systemd.user.services.openbao-unseal.Install.WantedBy or [ ];
  unsealType = c.systemd.user.services.openbao-unseal.Service.Type or null;
  serverExecStartPost = c.systemd.user.services.openbao.Service.ExecStartPost or null;
  serverTimeoutStartSec = c.systemd.user.services.openbao.Service.TimeoutStartSec or null;
  serverEnv = c.systemd.user.services.openbao.Service.Environment or [ ];
}"""


def as_list(value) -> list:
    if value is None:
        return []
    return value if isinstance(value, list) else [value]


def parse_env_call(line: str) -> tuple[bool, dict, list[str]]:
    """`-/nix/store/…/env K=V … CMD ARGS` -> (ignore-failure, {K: V}, CMD ARGS).

    The unit line is split the way systemd does for unquoted words. A line that
    does not go through `env` yields no variables and its whole argv."""
    ignore = line.startswith("-")
    words = shlex.split(line.lstrip("-"))
    env: dict = {}
    if words and os.path.basename(words[0]) == "env":
        words = words[1:]
        while words and re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", words[0]):
            key, _, value = words.pop(0).partition("=")
            env[key] = value
    return ignore, env, words


def seconds(value) -> float | None:
    """A systemd time span as seconds: 90, "90", "90s", "1min 30s"."""
    if isinstance(value, (int, float)):
        return float(value)
    if not isinstance(value, str):
        return None
    total, matched = 0.0, False
    for num, unit in re.findall(r"(\d+(?:\.\d+)?)\s*([a-z]*)", value):
        matched = True
        mult = {"": 1, "s": 1, "sec": 1, "min": 60, "m": 60, "h": 3600}.get(unit)
        if mult is None:
            return None
        total += float(num) * mult
    return total if matched else None


def main() -> int:
    nix = find_nix()
    if nix is None:
        skip("nix is not installed")

    got = nix_eval(nix, APPLY)
    if got.returncode != 0:
        # Tell "this machine cannot evaluate the flake offline" (SKIP) from
        # "the module is broken" (FAIL): the probe reads one attribute that
        # does not touch any OpenBao file.
        probe = nix_eval(nix, "c: c.home.username")
        if probe.returncode != 0:
            tail = probe.stderr.strip().splitlines()[-1][:200] if probe.stderr.strip() else "no output"
            skip(f"the flake does not evaluate offline (inputs not in the store?): {tail}")
        bad("evaluate", got.stderr.strip()[-800:])
        return 1
    data = json.loads(got.stdout)
    hcl = data["hcl"]
    blocks = listeners(hcl)

    # 1. loopback only
    if len(blocks) < 2:
        bad("listener count", f"expected a local and a forwarded listener, found {len(blocks)}")
    else:
        ok("listener count", f"{len(blocks)} tcp listeners rendered")
    for b in blocks:
        for key in ("address", "cluster_address"):
            if key in b and host(str(b[key])) != "127.0.0.1":
                bad("loopback only", f"listener {key} = {b[key]!r} is not 127.0.0.1")
            elif key in b:
                ok("loopback only", f"{key} {b[key]}")
        if "address" not in b:
            bad("loopback only", f"listener without an address: {b}")

    # 2. exactly one forwarded listener, locked down
    xff = [b for b in blocks if any(k.startswith("x_forwarded_for_") for k in b)]
    plain = [b for b in blocks if b not in xff]
    forwarded = None
    if len(xff) != 1:
        bad("one forwarded listener", f"{len(xff)} listeners carry x_forwarded_for_* settings, want exactly 1")
    else:
        forwarded = xff[0]
        ok("one forwarded listener", f"{forwarded['address']} carries the x_forwarded_for_* settings")
        want = {
            "x_forwarded_for_authorized_addrs": "127.0.0.1",
            "x_forwarded_for_reject_not_present": True,
            "x_forwarded_for_reject_not_authorized": True,
        }
        for key, value in want.items():
            if forwarded.get(key) != value:
                bad("forwarded lockdown", f"{key} = {forwarded.get(key)!r}, want {value!r}")
            else:
                ok("forwarded lockdown", f"{key} = {value!r}")
        if forwarded.get("x_forwarded_for_hop_skips", 0) != 0:
            bad("forwarded lockdown", f"x_forwarded_for_hop_skips = {forwarded['x_forwarded_for_hop_skips']!r}; Serve sets one value, so it must be 0")
        else:
            ok("forwarded lockdown", "hop_skips is 0 (Serve sets a single X-Forwarded-For value)")
    if not plain:
        bad("local listener", "no listener without x_forwarded_for_* settings; local clients would be refused")

    # 3. Serve targets the forwarded listener
    serve_env = data["serveEnv"]
    target = env_value(serve_env, "OPENBAO_SERVE_TARGET")
    port = env_value(serve_env, "OPENBAO_SERVE_PORT")
    if forwarded is not None:
        if target != f"http://{forwarded['address']}":
            bad("serve target", f"OPENBAO_SERVE_TARGET = {target!r}, want http://{forwarded['address']}")
        else:
            ok("serve target", f"Serve forwards to {target}, the forwarded listener")
    if port != SERVE_PORT:
        bad("serve port", f"OPENBAO_SERVE_PORT = {port!r}, want {SERVE_PORT}")
    else:
        ok("serve port", f"Serve publishes https on {port}")
    exec_start = data["serveExecStart"]
    exec_start = exec_start if isinstance(exec_start, list) else [exec_start]
    if len(exec_start) != 1 or not exec_start[0].endswith(" start"):
        bad("serve start", f"ExecStart {exec_start!r} does not run the start action")
    else:
        ok("serve start", "ExecStart runs the start action")
    if "openbao.service" not in data["serveAfter"]:
        bad("serve order", f"After = {data['serveAfter']!r} lacks openbao.service")
    else:
        ok("serve order", "openbao-serve.service is ordered after openbao.service")

    # 4. local clients stay on a plain listener
    plain_urls = {f"http://{b['address']}" for b in plain if "address" in b}
    forwarded_url = f"http://{forwarded['address']}" if forwarded else None
    clients = {
        "session BAO_ADDR": data["sessionBaoAddr"],
        "openbao-unseal BAO_ADDR": env_value(data["unsealEnv"], "BAO_ADDR"),
        "openbao ExecStartPost BAO_ADDR": parse_env_call((as_list(data["serverExecStartPost"]) or [""])[0])[1].get("BAO_ADDR"),
        "openbao-snapshot BAO_ADDR": env_value(data["snapshotEnv"], "BAO_ADDR"),
        "api_addr": top_level_scalars(hcl).get("api_addr"),
    }
    for name, url in clients.items():
        if url == forwarded_url:
            bad("local clients", f"{name} = {url!r} is the forwarded listener; it sends no X-Forwarded-For and would get 400")
        elif url not in plain_urls:
            bad("local clients", f"{name} = {url!r} names no plain listener ({sorted(plain_urls)})")
        else:
            ok("local clients", f"{name} = {url}")

    # 5. every server start unseals
    check_unseal_on_start(data, plain_urls)

    print(f"\npassed {PASS}, failed {FAIL} ({(time.perf_counter() - START):.1f} s)")
    return 1 if FAIL else 0


if __name__ == "__main__":
    sys.exit(main())
