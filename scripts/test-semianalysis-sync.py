#!/usr/bin/env python3
# Paths: scripts/semianalysis_sync.py scripts/test-semianalysis-sync.py
"""semianalysis-sync suite: where the passport cookie comes from.

Since S04 of mission openbao-secret-delivery the homelab unit runs
scripts/semianalysis_sync.py under `bao-exec host/homelab/pi-semianalysis-cookie`,
which puts the cookie text into PI_SEMIANALYSIS_COOKIE. These checks pin that
contract offline: no network, no vault, the cookie file pointed at a temp path.

    python3 scripts/test-semianalysis-sync.py

See docs/ci-tests/semianalysis-sync.md.
"""

from __future__ import annotations

import importlib.util
import os
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("semianalysis_sync", ROOT / "scripts/semianalysis_sync.py")
assert spec and spec.loader
sync = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sync)

PASS = 0
FAIL = 0


def check(name: str, ok: bool, detail: str = "") -> None:
    global PASS, FAIL
    if ok:
        PASS += 1
        print(f"PASS {name}")
    else:
        FAIL += 1
        print(f"FAIL {name}{': ' + detail if detail else ''}")


def with_env(value: str | None):
    if value is None:
        os.environ.pop(sync.COOKIE_ENV, None)
    else:
        os.environ[sync.COOKIE_ENV] = value


def main() -> int:
    saved = os.environ.get(sync.COOKIE_ENV)
    with tempfile.TemporaryDirectory() as tmp:
        cookie_file = Path(tmp) / "pi-semianalysis-cookie"
        sync.COOKIE_FILE = str(cookie_file)
        logged: list[str] = []
        sync.log = logged.append
        try:
            with_env("passport_session_id=from-env")
            check("the environment variable is read", sync.cookie_header() == "passport_session_id=from-env")

            cookie_file.write_text("passport_session_id=from-file\n")
            check("the environment wins over a leftover file",
                  sync.cookie_header() == "passport_session_id=from-env")

            with_env("  a=1;\n b=2 ;\n\n")
            check("pairs split on ; and newlines are joined with '; '", sync.cookie_header() == "a=1; b=2")

            with_env("")
            check("an empty variable means no cookie, and the file is not consulted",
                  sync.cookie_header() is None)

            with_env(None)
            check("unset variable: the file is the fallback",
                  sync.cookie_header() == "passport_session_id=from-file")
            cookie_file.unlink()
            check("unset variable and no file: no cookie", sync.cookie_header() is None)

            # The articles stream is skipped without a cookie; the log names the
            # source and never fetches.
            sync.fetch = lambda *a, **k: (_ for _ in ()).throw(AssertionError("fetched"))
            with_env("")
            got = sync.sync("articles", os.path.join(tmp, "articles"), "articles")
            check("no cookie: articles are skipped without a request", got == 0)
            check("the skip names the variable, not a value",
                  logged[-1:] == [f"articles: skipped, no cookie in ${sync.COOKIE_ENV}"], repr(logged[-1:]))
            with_env(None)
            sync.sync("articles", os.path.join(tmp, "articles"), "articles")
            check("with the variable unset the skip names the file",
                  logged[-1] == f"articles: skipped, no cookie in {cookie_file}", repr(logged[-1]))

            # A cookie from the environment is what the request carries.
            seen = {}

            def fake_fetch(stream, cookie=None, tries=3):
                seen["cookie"] = cookie
                return [], None

            sync.fetch = fake_fetch
            with_env("passport_session_id=abc")
            sync.sync("articles", os.path.join(tmp, "articles"), "articles")
            check("the request carries the cookie from the environment",
                  seen.get("cookie") == "passport_session_id=abc")
            check("no log line ever holds the cookie value",
                  not any("abc" in line or "from-env" in line for line in logged))
        finally:
            with_env(saved)

    print(f"\nsemianalysis-sync: {PASS} passed, {FAIL} failed")
    return 1 if FAIL else 0


if __name__ == "__main__":
    sys.exit(main())
