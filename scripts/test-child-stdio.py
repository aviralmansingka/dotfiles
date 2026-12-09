#!/usr/bin/env python3
# Paths: pi/.pi/agent/extensions/** pi/bin/**

import re
import subprocess
import sys
import time
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent

JS_SYNC_RE = re.compile(r"\b(execFileSync|execSync)\s*\(")
PY_CALL_RE = re.compile(r"\b(?:subprocess\.(?:run|check_output|check_call|Popen)|os\.popen)\s*\(")
PY_STDOUT_PIPE_RE = re.compile(r"\bstdout\s*=\s*(?:subprocess\.)?PIPE\b")
PY_STDERR_RE = re.compile(r"\bstderr\s*=")
STDIO_RE = re.compile(r"\bstdio\b")

REGION_CAP = 4000

INTENTIONAL_INHERIT = {
    # "pipe"] — so the entries were deleted and the lint enforces the
    "pi/.pi/agent/extensions/nvim-open.ts": [
        {
            "needle": "(command, args, options)",
            "reason": (
                "injectable seam wrapper; it forwards options verbatim and "
                "every caller passes an explicit stdio (audited: 6 sites)"
            ),
        },
    ],
    "pi/.pi/agent/extensions/tool-call-renderer-public.test.mjs": [
        {
            "needle": "git init --quiet",
            "reason": "test harness: scratch git repo in a mkdtemp dir; stderr goes to the runner log, not a user TTY",
        },
    ],
}


def call_region(text: str, open_idx: int) -> str:
    depth = 0
    i = open_idx
    n = len(text)
    while i < n and i - open_idx < REGION_CAP:
        ch = text[i]
        if ch == "(":
            depth += 1
        elif ch == ")":
            depth -= 1
            if depth == 0:
                return text[open_idx : i + 1]
        i += 1
    return text[open_idx : open_idx + REGION_CAP]


def line_is_comment(line_text: str) -> bool:
    stripped = line_text.lstrip()
    return stripped.startswith(("//", "*", "/*", "#"))


def scan_js(text: str):
    for match in JS_SYNC_RE.finditer(text):
        line_start = text.rfind("\n", 0, match.start()) + 1
        line_end = text.find("\n", match.start())
        if line_end == -1:
            line_end = len(text)
        if line_is_comment(text[line_start:line_end]):
            continue
        region = call_region(text, match.end() - 1)
        if not STDIO_RE.search(region):
            yield (text.count("\n", 0, match.start()) + 1, match.group(1), region)


def scan_py(text: str):
    for match in PY_CALL_RE.finditer(text):
        line_start = text.rfind("\n", 0, match.start()) + 1
        line_end = text.find("\n", match.start())
        if line_end == -1:
            line_end = len(text)
        if line_is_comment(text[line_start:line_end]):
            continue
        region = call_region(text, match.end() - 1)
        fn = match.group(0)[:-1].strip()
        if fn == "os.popen":
            yield (text.count("\n", 0, match.start()) + 1, fn, region)
        elif "capture_output" in region:
            continue
        elif PY_STDOUT_PIPE_RE.search(region) and not PY_STDERR_RE.search(region):
            yield (text.count("\n", 0, match.start()) + 1, fn, region)


def tracked_scope():
    if subprocess.run(
        ["git", "rev-parse", "--is-inside-work-tree"],
        cwd=REPO, capture_output=True,
    ).returncode != 0:
        print(f"FAIL: {REPO} is not a git work tree; cannot enumerate scope")
        sys.exit(1)
    out = subprocess.run(
        ["git", "ls-files", "pi/.pi/agent/extensions", "pi/bin"],
        cwd=REPO, capture_output=True, text=True, check=True,
    ).stdout.splitlines()
    files = [f for f in out if f.endswith((".ts", ".mjs", ".py"))]
    for f in out:
        if "/" in f and "." not in f.rsplit("/", 1)[-1] and f.startswith("pi/bin/"):
            try:
                first = (REPO / f).read_text(encoding="utf-8", errors="replace").splitlines()[0]
            except (OSError, IndexError):
                continue
            if "python" in first:
                files.append(f)
    return sorted(files)


def main() -> int:
    started = time.monotonic()
    files = tracked_scope()
    flags = []
    scanned_calls = 0
    for rel in files:
        path = REPO / rel
        text = path.read_text(encoding="utf-8", errors="replace")
        scanner = scan_js if rel.endswith((".ts", ".mjs")) else scan_py
        all_calls = JS_SYNC_RE if rel.endswith((".ts", ".mjs")) else PY_CALL_RE
        scanned_calls += len(all_calls.findall(text))
        for lineno, fn, region in scanner(text):
            flags.append((rel, lineno, fn, region))

    used_entries = set()
    offenders = []
    for rel, lineno, fn, region in flags:
        entries = INTENTIONAL_INHERIT.get(rel, [])
        allowed = None
        for idx, entry in enumerate(entries):
            if entry.get("allow_all") or (
                "needle" in entry and entry["needle"] in region
            ):
                allowed = entry
                used_entries.add((rel, idx))
                break
        if allowed is None:
            offenders.append((rel, lineno, fn, region))

    stale = []
    for rel, entries in INTENTIONAL_INHERIT.items():
        if not (REPO / rel).exists():
            stale.append((rel, "<missing file>"))
            continue
        for idx, entry in enumerate(entries):
            if (rel, idx) not in used_entries:
                stale.append((rel, entry.get("needle") or "allow_all"))

    fail = False
    for rel, lineno, fn, region in offenders:
        first_line = region.splitlines()[0][:100]
        print(f"FAIL {rel}:{lineno}: captured {fn} without stdio — "
              f"child stderr inherits the TTY (#291 class): {first_line}")
        fail = True
    for rel, ident in stale:
        print(f"FAIL stale INTENTIONAL_INHERIT entry in {rel}: {ident} "
              f"matches no flagged call — remove or update it")
        fail = True

    elapsed = time.monotonic() - started
    if fail:
        print(f"child-stdio: FAILED ({len(files)} files, {scanned_calls} captured "
              f"calls, {len(flags)} flagged, {len(offenders)} unguarded) "
              f"in {elapsed:.2f}s")
        return 1
    print(f"child-stdio: passed — {len(files)} files, {scanned_calls} captured "
          f"calls scanned, {len(flags) - len(offenders)} allowlisted, "
          f"0 unguarded ({elapsed:.2f}s)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
