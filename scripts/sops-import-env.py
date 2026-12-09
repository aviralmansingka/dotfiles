#!/usr/bin/env python3

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

DEFAULT_NAMES = ["pi-stt-worker", "pi-telegram", "pi-whatsapp"]

PROFILE_PATHS = [
    "~/.nix-profile/bin/sops",
    "/etc/profiles/per-user/$USER/bin/sops",
    "/run/current-system/sw/bin/sops",
]

NIX_SOPS_ATTR = "nixpkgs#sops"

NIX_PATHS = [
    "~/.nix-profile/bin/nix",
    "/nix/var/nix/profiles/default/bin/nix",
]


def fail(message: str) -> None:
    print(f"sops-import-env: {message}", file=sys.stderr, flush=True)
    sys.exit(1)


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Import plaintext env files into a sops file.",
        epilog="Each argument is NAME or NAME=PATH; a bare NAME means ~/.config/NAME.env.",
    )
    parser.add_argument(
        "--sops-file",
        default="secrets/homelab.yaml",
        help="sops file to write (default: secrets/homelab.yaml)",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="read and hash the sources, print the plan, change nothing",
    )
    parser.add_argument(
        "--allow-missing",
        action="store_true",
        help="skip a source that does not exist instead of failing",
    )
    parser.add_argument(
        "sources",
        nargs="*",
        metavar="NAME[=PATH]",
        help=f"env files to import (default: {' '.join(DEFAULT_NAMES)})",
    )
    return parser.parse_args(argv)


def resolve(name: str, path: str | None) -> tuple[str, Path]:
    if path is not None:
        return name, Path(path).expanduser()
    return name, Path.home() / ".config" / f"{name}.env"


def key_name(name: str) -> str:
    return name if name.endswith(".env") else f"{name}.env"


def candidates():
    override = os.environ.get("SOPS_BIN")
    if override:
        yield "SOPS_BIN", Path(shutil.which(override) or override).expanduser()
    for raw in PROFILE_PATHS:
        yield "nix profile", Path(os.path.expandvars(raw)).expanduser()
    found = shutil.which("sops")
    if found:
        yield "PATH", Path(found)


def nix_bin() -> str | None:
    for raw in NIX_PATHS:
        path = Path(os.path.expandvars(raw)).expanduser()
        if path.is_file() and os.access(path, os.X_OK):
            return str(path)
    return shutil.which("nix")


def nix_sops() -> tuple[str, Path] | None:
    nix = nix_bin()
    if not nix:
        return None
    result = subprocess.run(
        [
            nix,
            "--extra-experimental-features",
            "nix-command flakes",
            "build",
            "--no-link",
            "--print-out-paths",
            NIX_SOPS_ATTR,
        ],
        capture_output=True,
        timeout=600,
    )
    if result.returncode != 0:
        return None
    out = result.stdout.decode().strip().splitlines()
    if not out:
        return None
    return f"nix build {NIX_SOPS_ATTR}", Path(out[0]) / "bin" / "sops"


def sops_version(sops: str) -> str:
    result = subprocess.run([sops, "--version"], capture_output=True, timeout=60)
    lines = result.stdout.decode(errors="replace").strip().splitlines()
    return lines[0] if lines else "version unknown"


def sops_bin() -> str:
    override = os.environ.get("SOPS_BIN")
    if override and not Path(shutil.which(override) or override).expanduser().is_file():
        fail(f"SOPS_BIN={override} is not a file; unset it or point it at the sops binary")
    looked = []
    for how, path in candidates():
        looked.append(f"{path} ({how})")
        if path.is_file() and os.access(path, os.X_OK):
            sops = str(path)
            print(f"sops: {sops} ({sops_version(sops)}) via {how}", flush=True)
            return sops
    if nix_bin():
        found = nix_sops()
        if found and found[1].is_file():
            how, path = found
            looked.append(f"{path} ({how})")
            sops = str(path)
            print(f"sops: {sops} ({sops_version(sops)}) via {how}", flush=True)
            return sops
        looked.append(f"{NIX_SOPS_ATTR} via nix build (no result)")
    fail(
        "no sops binary. Run the recipe through nix: "
        "`nix shell nixpkgs#sops -c just secrets-import …`, or set "
        "SOPS_BIN=/path/to/sops.\n  looked at: " + ", ".join(looked)
    )


def sops_set(sops: str, sops_file: Path, key: str, value: str) -> None:
    payload = json.dumps(value).encode()
    result = subprocess.run(
        [sops, "set", "--idempotent", "--value-stdin", str(sops_file), f'["{key}"]'],
        input=payload,
        capture_output=True,
    )
    if result.returncode != 0:
        fail(
            f"sops set {key} failed ({result.returncode}): "
            f"{result.stderr.decode(errors='replace').strip()}"
        )


def sops_get(sops: str, sops_file: Path, key: str) -> bytes:
    result = subprocess.run(
        [sops, "decrypt", "--extract", f'["{key}"]', str(sops_file)],
        capture_output=True,
    )
    if result.returncode != 0:
        fail(
            f"sops decrypt {key} failed ({result.returncode}): "
            f"{result.stderr.decode(errors='replace').strip()}"
        )
    return result.stdout


def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()[:16]


def main(argv: list[str]) -> int:
    args = parse_args(argv)
    sops = sops_bin()

    sops_file = Path(args.sops_file)
    if not sops_file.exists():
        fail(f"no sops file at {sops_file}")

    pairs = []
    for spec in args.sources or DEFAULT_NAMES:
        name, _, path = spec.partition("=")
        pairs.append(resolve(name, path or None))

    absent = [(key_name(name), source) for name, source in pairs if not source.exists()]
    if absent and not args.allow_missing:
        first, path = absent[0]
        others = ", ".join(key for key, _ in absent)
        fail(
            f"no source at {path} (missing: {others}) — a bare NAME reads this "
            "machine's ~/.config copy, and the env files for a remote host live on "
            "that host, so copy them here and pass NAME=PATH for each."
        )

    planned = 0
    for name, source in pairs:
        key = key_name(name)
        if not source.exists():
            print(f"skip {key}: no source at {source}")
            continue
        value = source.read_text()
        planned += 1
        if args.dry_run:
            print(f"would set {key} ({len(value)} bytes, sha256:{digest(value.encode())})")
            continue
        assert sops is not None
        sops_set(sops, sops_file, key, value)
        if sops_get(sops, sops_file, key) != value.encode():
            fail(f"{key} did not round-trip; the file is now inconsistent, check `sops -d {sops_file}`")
        print(f"ok {key}: {len(value)} bytes, sha256:{digest(value.encode())}, verified")

    if args.dry_run:
        print(f"dry run: {planned} source(s), {sops_file} unchanged")
    else:
        print(f"imported {planned} key(s) into {sops_file}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
