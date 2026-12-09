#!/usr/bin/env python3

from __future__ import annotations

import hashlib
import importlib.util
import json
import os
import re
import shlex
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = Path(os.environ.get("BAO_ROTATE_ROOT") or HERE.parent).resolve()
KEY = "openbao-approle.json"
os.environ.setdefault("SOPS_DISABLE_VERSION_CHECK", "1")
HOSTS_LIST = re.compile(r"^\s*hosts\s*=\s*\[([^\]]*)\];", re.MULTILINE)


def fail(message: str) -> None:
    print(f"bao-rotate: {message}", file=sys.stderr, flush=True)
    sys.exit(1)


def workstations() -> list[str]:
    nix = ROOT / "nix" / "services" / "openbao.nix"
    match = HOSTS_LIST.search(nix.read_text()) if nix.is_file() else None
    if not match:
        fail(f"no `hosts = [ ... ];` list in {nix}")
    return sorted(re.findall(r'"([^"]+)"', match.group(1)))


def load_yaml(path: Path):
    try:
        import yaml  # noqa: PLC0415

        return yaml.safe_load(path.read_text())
    except ImportError:
        out = subprocess.run(
            ["ruby", "-ryaml", "-rjson", "-e",
             "print YAML.safe_load(File.read(ARGV.fetch(0))).to_json", str(path)],
            capture_output=True, text=True, timeout=30, check=True,
        )
        return json.loads(out.stdout)


def has_rule(rel: str) -> bool:
    config = ROOT / ".sops.yaml"
    if not config.is_file():
        return False
    rules = (load_yaml(config) or {}).get("creation_rules") or []
    return any(
        isinstance(r, dict) and isinstance(r.get("path_regex"), str)
        and re.search(r["path_regex"], rel)
        for r in rules
    )


def sops_bin() -> str:
    spec = importlib.util.spec_from_file_location("sops_import_env", HERE / "sops-import-env.py")
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(module)
    return module.sops_bin()


def remote(args: list[str], stdin=subprocess.DEVNULL) -> subprocess.CompletedProcess:
    cmd = shlex.split(os.environ.get("BAO_ROTATE_CMD", "openbao-hosts")) + args
    target = os.environ.get("BAO_ROTATE_SSH", "homelab")
    if target:
        cmd = ["ssh", "-o", "BatchMode=yes", target, " ".join(shlex.quote(c) for c in cmd)]
    return subprocess.run(cmd, stdin=stdin, capture_output=True, timeout=120)


def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()[:16]


def sops_env() -> dict:
    env = dict(os.environ)
    env.setdefault("SOPS_DISABLE_VERSION_CHECK", "1")
    return env


def store(sops: str, rel: str, value: str) -> None:
    path = ROOT / rel
    if path.exists():
        result = subprocess.run(
            [sops, "set", "--value-stdin", rel, f'["{KEY}"]'],
            input=json.dumps(value).encode(), capture_output=True, cwd=ROOT, env=sops_env(),
        )
        if result.returncode != 0:
            fail(f"sops set failed ({result.returncode}): {result.stderr.decode(errors='replace').strip()}")
        return
    doc = f"{KEY}: {json.dumps(value)}\n".encode()
    result = subprocess.run(
        [sops, "--config", str(ROOT / ".sops.yaml"), "encrypt",
         "--filename-override", rel, "--input-type", "yaml", "--output-type", "yaml",
         "/dev/stdin"],
        input=doc, capture_output=True, cwd=ROOT, env=sops_env(),
    )
    if result.returncode != 0 or not result.stdout.startswith(KEY.encode()):
        fail(f"sops encrypt failed ({result.returncode}): {result.stderr.decode(errors='replace').strip()}")
    tmp = path.with_name(f".{path.name}.tmp")
    tmp.write_bytes(result.stdout)
    tmp.replace(path)


def read_back(sops: str, rel: str) -> bytes:
    result = subprocess.run(
        [sops, "decrypt", "--extract", f'["{KEY}"]', rel],
        capture_output=True, cwd=ROOT, env=sops_env(),
    )
    if result.returncode != 0:
        fail(f"sops decrypt failed ({result.returncode}): {result.stderr.decode(errors='replace').strip()}")
    return result.stdout


def main(argv: list[str]) -> int:
    if len(argv) != 1 or argv[0].startswith("-"):
        print("usage: bao-rotate HOST   (one of the workstations in nix/services/openbao.nix)",
              file=sys.stderr)
        return 2
    host = argv[0]
    known = workstations()
    if host not in known:
        fail(
            f"{host!r} is not a workstation host ({', '.join(known)}); fleet hosts keep "
            "the credential the provisioner delivers and have no sops file"
        )
    rel = f"secrets/{host}.yaml"
    if not has_rule(rel):
        fail(
            f"no .sops.yaml rule matches {rel}; the owner adds it (admin + {host}'s "
            "recipient, docs/secrets.md \"One access file per host\") before the first rotate"
        )
    sops = sops_bin()

    minted = remote(["mint", host])
    accessor = ""
    for line in minted.stderr.decode(errors="replace").splitlines():
        if line.startswith("secret_id_accessor "):
            accessor = line.split(" ", 1)[1].strip()
        else:
            print(line, file=sys.stderr)
    if minted.returncode != 0:
        fail(f"mint on {os.environ.get('BAO_ROTATE_SSH', 'homelab') or 'this host'} exited {minted.returncode}")
    try:
        cred = json.loads(minted.stdout)
    except ValueError:
        fail("mint returned something that is not JSON; nothing stored, nothing pruned")
    if not (isinstance(cred, dict) and set(cred) == {"role_id", "secret_id"}
            and all(isinstance(v, str) and v for v in cred.values())):
        fail("mint returned a document without exactly role_id and secret_id; nothing stored, nothing pruned")
    if not accessor:
        fail("mint reported no accessor; nothing stored, nothing pruned")
    value = json.dumps(cred, separators=(",", ":"), sort_keys=True)
    del cred, minted

    store(sops, rel, value)
    if read_back(sops, rel) != value.encode():
        fail(f"{KEY} in {rel} did not round-trip; old SecretIDs NOT pruned, check `sops -d {rel}`")
    print(f"ok {rel} {KEY}: {len(value)} bytes, sha256:{digest(value.encode())}, verified")

    pruned = remote(["prune", host, "--keep", accessor])
    sys.stderr.write(pruned.stderr.decode(errors="replace"))
    if pruned.returncode != 0:
        fail(f"prune exited {pruned.returncode}; the new SecretID is stored, the old one may still work")
    print(f"pruned: every other SecretID of host-{host} is destroyed; deploy {host} to deliver the new one")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
