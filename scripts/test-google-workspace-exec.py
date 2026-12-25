#!/usr/bin/env python3
# Paths: nix/packages/google-workspace-exec/** scripts/test-google-workspace-exec.py
from __future__ import annotations

import json
import os
import signal
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from urllib.parse import parse_qs

PACKAGE = Path(__file__).resolve().parents[1] / "nix/packages/google-workspace-exec"
MAIN = "owner@example.com"
OTHER = "second@example.com"


def account(name):
    return {"client_id": f"client-{name}", "client_secret": f"s&cret={name}",
            "refresh_token": f"1//refresh+{name}", "scopes": ["scope-a", "scope-b"]}


class Google(BaseHTTPRequestHandler):
    def do_POST(self):
        form = parse_qs(self.rfile.read(int(self.headers["Content-Length"])).decode())
        self.server.forms.append(form)
        refused = form["refresh_token"][0] in self.server.revoked
        body = {"error": "invalid_grant"} if refused else {
            "access_token": f"short-{len(self.server.forms)}", "expires_in": 3599}
        self.send_response(400 if refused else 200)
        self.end_headers()
        self.wfile.write(json.dumps(body).encode())

    def log_message(self, *_):
        pass


class GoogleWorkspaceExec(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.tmp = Path(scratch.name)
        self.run_dir = self.tmp / "run"
        self.run_dir.mkdir()
        self.google = HTTPServer(("127.0.0.1", 0), Google)
        self.google.forms, self.google.revoked = [], set()
        threading.Thread(target=self.google.serve_forever, daemon=True).start()
        self.addCleanup(self.google.server_close)
        self.addCleanup(self.google.shutdown)

        bin_dir = self.tmp / "bin"
        bin_dir.mkdir()
        (self.tmp / "accounts.json").write_text(json.dumps({MAIN: account("main"), OTHER: account("other")}))
        self.script(bin_dir / "bao-exec", f"""
[ ! -e {self.tmp}/sealed ] || {{ echo "bao-exec: sealed" >&2; exit 70; }}
[ "$1" = google-workspace ]
echo "$BAO_EXEC_CREDENTIAL_FILE" >{self.tmp}/credential
shift 2
GOOGLE_WORKSPACE_ACCOUNTS="$(cat {self.tmp}/accounts.json)" USER_GOOGLE_EMAIL={MAIN} exec "$@"
""")
        self.script(bin_dir / "google-workspace-mint", (PACKAGE / "mint.sh").read_text())
        self.exe = bin_dir / "google-workspace-exec"
        self.script(self.exe, (PACKAGE / "google-workspace-exec.sh").read_text())
        self.env = {
            "PATH": f"{bin_dir}:{os.environ['PATH']}", "HOME": str(self.tmp),
            "XDG_RUNTIME_DIR": str(self.run_dir), "NO_PROXY": "127.0.0.1", "no_proxy": "127.0.0.1",
            "GOOGLE_TOKEN_URL": f"http://127.0.0.1:{self.google.server_port}/token",
            "GOOGLE_OAUTH_CLIENT_SECRET": "stale",
        }

    def script(self, path, text):
        path.write_text("#!/usr/bin/env bash\nset -euo pipefail\n" + text)
        path.chmod(0o755)

    def run_exec(self, *command, **kwargs):
        return subprocess.run([self.exe, "--", *command], env=self.env, text=True,
                              capture_output=True, timeout=30, **kwargs)

    def start(self, command, **env):
        process = subprocess.Popen([self.exe, "--", "sh", "-c", command], env={**self.env, **env},
                                   text=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        self.addCleanup(process.stdout.close)
        return process, process.stdout.readline().strip()

    def gone(self, path, seconds=8):
        deadline = time.monotonic() + seconds
        while Path(path).exists() and time.monotonic() < deadline:
            time.sleep(0.1)
        return not Path(path).exists()

    def test_the_command_sees_only_short_lived_tokens(self):
        out = self.run_exec("sh", "-c", 'env; cat "$WORKSPACE_MCP_CREDENTIALS_DIR"/*.json; '
                            'stat -c %a "$WORKSPACE_MCP_CREDENTIALS_DIR"/*.json')
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertIn("short-1", out.stdout)
        self.assertIn(f"USER_GOOGLE_EMAIL={MAIN}", out.stdout)
        self.assertIn("600\n600", out.stdout)
        for secret in ("refresh", "client-", "s&cret", "stale", "BAO_EXEC", "GOOGLE_WORKSPACE_ACCOUNTS"):
            self.assertNotIn(secret, out.stdout + out.stderr)
        self.assertEqual(self.google.forms[0], {
            "client_id": ["client-main"], "client_secret": ["s&cret=main"],
            "refresh_token": ["1//refresh+main"], "grant_type": ["refresh_token"]})
        self.assertEqual((self.tmp / "credential").read_text().strip(),
                         f"{self.tmp}/.config/openbao/google-workspace-approle.json")

    def test_the_token_file_carries_scopes_and_a_utc_expiry(self):
        out = self.run_exec("sh", "-c", f'cat "$WORKSPACE_MCP_CREDENTIALS_DIR/{MAIN}.json"')
        token = json.loads(out.stdout)
        self.assertEqual(set(token), {"token", "scopes", "expiry"})
        self.assertEqual(token["scopes"], ["scope-a", "scope-b"])
        left = time.mktime(time.strptime(token["expiry"], "%Y-%m-%dT%H:%M:%S")) - time.mktime(time.gmtime())
        self.assertAlmostEqual(left, 3599, delta=30)

    def test_stdin_and_the_exit_code_pass_through_and_the_tokens_are_removed(self):
        out = self.run_exec("sh", "-c", "cat; exit 7", input="hello")
        self.assertEqual((out.returncode, out.stdout), (7, "hello"))
        self.assertEqual(list(self.run_dir.iterdir()), [])

    def test_it_does_not_start_without_a_token_for_the_main_account(self):
        cases = {
            "invalid_grant": lambda: self.google.revoked.add("1//refresh+main"),
            "sealed": (self.tmp / "sealed").touch,
            "unreachable": lambda: self.env.update(GOOGLE_TOKEN_URL="http://127.0.0.1:1/token"),
            "not a map": lambda: (self.tmp / "accounts.json").write_text("{}"),
        }
        for want, breaks in cases.items():
            with self.subTest(want):
                breaks()
                out = self.run_exec("echo", "started")
                self.assertEqual(out.returncode, 1)
                self.assertNotIn("started", out.stdout)
                self.assertIn(want, out.stderr)
                self.assertNotIn("refresh+", out.stderr)
                self.assertEqual(list(self.run_dir.iterdir()), [])
                self.google.revoked.clear()
                (self.tmp / "sealed").unlink(missing_ok=True)
                self.env["GOOGLE_TOKEN_URL"] = f"http://127.0.0.1:{self.google.server_port}/token"

    def test_a_second_account_that_fails_is_left_out(self):
        self.google.revoked.add("1//refresh+other")
        out = self.run_exec("sh", "-c", 'cd "$WORKSPACE_MCP_CREDENTIALS_DIR"; ls *.json')
        self.assertEqual((out.returncode, out.stdout), (0, f"{MAIN}.json\n"))
        self.assertIn(f"{OTHER}: Google refused the refresh token (HTTP 400: invalid_grant)", out.stderr)

    def test_tokens_are_renewed_while_the_command_runs(self):
        process, path = self.start(f'echo "$WORKSPACE_MCP_CREDENTIALS_DIR/{MAIN}.json"; exec sleep 30',
                                   GOOGLE_WORKSPACE_RENEW_SECONDS="1")
        first = json.loads(Path(path).read_text())["token"]
        deadline = time.monotonic() + 15
        while json.loads(Path(path).read_text())["token"] == first and time.monotonic() < deadline:
            time.sleep(0.2)
        self.assertNotEqual(json.loads(Path(path).read_text())["token"], first)
        process.terminate()
        self.assertEqual(process.wait(10), 143)

    def test_a_stop_ends_the_command_and_removes_the_tokens(self):
        process, line = self.start('echo "$$ $WORKSPACE_MCP_CREDENTIALS_DIR"; exec sleep 30')
        pid, path = line.split()
        process.terminate()
        self.assertEqual(process.wait(10), 143)
        self.assertFalse(Path(path).exists())
        time.sleep(0.2)
        with self.assertRaises(ProcessLookupError):
            os.kill(int(pid), 0)

    def test_a_killed_wrapper_leaves_no_tokens(self):
        process, line = self.start('echo "$$ $WORKSPACE_MCP_CREDENTIALS_DIR"; exec sleep 30')
        pid, path = line.split()
        self.addCleanup(os.kill, int(pid), signal.SIGKILL)
        process.kill()
        process.wait(10)
        self.assertTrue(self.gone(path))


if __name__ == "__main__":
    unittest.main(verbosity=2, argv=sys.argv)
