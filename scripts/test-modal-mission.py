#!/usr/bin/env python3
# Paths: infra/modal/mission/** scripts/test-modal-mission.py
"""Offline checks for infra/modal/mission: no Modal account, no network.

The sandbox runner's script really runs under bash here, with a fake harness
and a scratch $HOME; app.py is imported with the real modal client (through
`uv run --with modal` when it is not installed) to prove the app definition
builds without credentials.
"""

import base64
import io
import json
import os
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
APP_DIR = ROOT / "infra" / "modal" / "mission"
MODAL_VERSION = "1.7.1"
sys.path.insert(0, str(APP_DIR))

import sandbox_run  # noqa: E402
import wake  # noqa: E402

FAKE_HARNESS = """#!/bin/sh
mkdir -p "$HOME/.pi/agent/sessions"
prev=$(cat "$HOME/.pi/agent/sessions/turns" 2>/dev/null || echo 0)
echo $((prev + 1)) > "$HOME/.pi/agent/sessions/turns"
echo "args: $*"
[ -n "${BRIEF:-}" ] && cat "$BRIEF"
echo "turn $((prev + 1))"
echo "to stderr" >&2
exit ${FAKE_EXIT:-0}
"""


def tarball(files):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tar:
        for name, data in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(data)
            tar.addfile(info, io.BytesIO(data))
    return buf.getvalue()


class SandboxScript(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)
        self.home = self.tmp / "home"
        self.home.mkdir()
        bin_dir = self.tmp / "bin"
        bin_dir.mkdir()
        harness = bin_dir / "pi"
        harness.write_text(FAKE_HARNESS)
        harness.chmod(0o755)
        self.env = dict(os.environ, HOME=str(self.home), PATH=f"{bin_dir}:{os.environ['PATH']}")

    def run_sandbox(self, argv, state=b"", files=None, **env):
        script = sandbox_run.script(argv, str(self.tmp / "work"), bool(state), files)
        stdin = base64.b64encode(state) if state else b""
        p = subprocess.run(["bash", "-c", script], input=stdin, capture_output=True, env=dict(self.env, **env))
        reply, out_state = sandbox_run.split_output(p.stdout.decode())
        return p.returncode, reply, out_state, p.stderr.decode()

    def test_reply_and_state_round_trip(self):
        code, reply, state, err = self.run_sandbox(["pi", "-p", "--session", "s 1", "hello world"])
        self.assertEqual(code, 0)
        self.assertEqual(reply, "args: -p --session s 1 hello world\nturn 1\n")
        self.assertIn("to stderr", err)
        shutil.rmtree(self.home / ".pi")
        code, reply, _, _ = self.run_sandbox(["pi", "again"], state=state)
        self.assertEqual((code, reply.splitlines()[-1]), (0, "turn 2"))

    def test_state_from_another_turn_seeds_the_home(self):
        seed = tarball({".pi/agent/sessions/turns": b"41\n", ".claude/projects/p/s.jsonl": b"{}\n"})
        _, reply, state, _ = self.run_sandbox(["pi"], state=seed)
        self.assertTrue(reply.endswith("turn 42\n"))
        with tarfile.open(fileobj=io.BytesIO(state)) as tar:
            names = set(tar.getnames())
        self.assertIn(".pi/agent/sessions/turns", names)
        self.assertIn(".claude/projects/p/s.jsonl", names)

    def test_brief_file_travels_with_the_command(self):
        brief = self.tmp / "dispatch" / "message.md"
        brief.parent.mkdir()
        brief.write_text("the brief, with 'quotes' and $dollars\n")
        files = sandbox_run.local_files(["pi", f"@{brief}"])
        self.assertEqual(list(files), [str(brief)])
        brief.unlink()
        _, reply, _, _ = self.run_sandbox(["pi", f"@{brief}"], files=files, BRIEF=str(brief))
        self.assertIn("the brief, with 'quotes' and $dollars", reply)

    def test_harness_failure_keeps_its_exit_code_and_state(self):
        code, _, state, _ = self.run_sandbox(["pi"], FAKE_EXIT="3")
        self.assertEqual(code, 3)
        self.assertTrue(state)

    def test_output_without_marker_is_all_reply(self):
        self.assertEqual(sandbox_run.split_output("just text"), ("just text", b""))


class SandboxConfig(unittest.TestCase):
    def test_tokens_pick_the_narrowest_principal_and_never_admin(self):
        tokens = {"*": "admin", "ana": "user", "ana/captain": "captain"}
        self.assertEqual(sandbox_run.actor_token("ana/captain", tokens), "captain")
        self.assertEqual(sandbox_run.actor_token("ana/scout", tokens), "user")
        self.assertEqual(sandbox_run.actor_token("bo/scout", tokens), "")
        self.assertEqual(sandbox_run.actor_token("bo/scout", {"*": "admin"}), "")

    def test_sandbox_env_carries_only_the_actor(self):
        env = sandbox_run.sandbox_env({
            "MISSION_DISPATCH_ACTOR": "ana/captain", "MISSION_DISPATCH_THREAD": "7",
            "MISSION_PUBLIC_BUS": "https://bus.example", "MISSION_BUS": "postgres://secret",
            "MISSION_BUS_TOKENS": json.dumps({"*": "admin", "ana": "user"}),
        })
        self.assertEqual(env, {"MISSION_DISPATCH_ACTOR": "ana/captain", "MISSION_DISPATCH_THREAD": "7",
                               "MISSION_BUS": "https://bus.example", "MISSION_BUS_TOKEN": "user",
                               "USER": "ana", "MISSION_ACTOR": "captain"})

    def test_resources_come_from_config(self):
        cfg = sandbox_run.config({"MISSION_SANDBOX_CPU": "2", "MISSION_SANDBOX_MEMORY_MB": "4096",
                                  "MISSION_SANDBOX_TIMEOUT_S": "600", "MISSION_SANDBOX_SECRETS": "a,b"})
        self.assertEqual(cfg, {"cpu": 2.0, "memory": 4096, "timeout": 600, "secrets": ["a", "b"]})
        self.assertEqual(sandbox_run.config({})["secrets"], ["mission-models"])


class Wake(unittest.TestCase):
    def test_only_a_person_starts_dispatch(self):
        self.assertEqual(wake.targets("person", {}), ["dispatch_sweep", "slack_sync"])
        self.assertEqual(wake.targets("agent", {}), ["slack_sync"])
        self.assertEqual(wake.targets("agent", {"MISSION_SLACK": "0"}), [])


class AppDefinition(unittest.TestCase):
    def test_app_imports_and_registers_its_functions(self):
        probe = ("import warnings; warnings.simplefilter('ignore'); import app; "
                 "print(','.join(sorted(app.app.registered_functions)), len(app.store))")
        try:
            import modal  # noqa: F401
            cmd = [sys.executable, "-c", probe]
        except ImportError:
            if not shutil.which("uv"):
                self.skipTest("neither the modal package nor uv is installed")
            cmd = ["uv", "run", "--quiet", "--no-project", "--with", f"modal=={MODAL_VERSION}", "python", "-c", probe]
        env = {k: v for k, v in os.environ.items() if not k.startswith(("MODAL_", "MISSION_R2"))}
        for r2, secrets in (("1", 2), ("0", 1)):
            p = subprocess.run(cmd, cwd=APP_DIR, capture_output=True, text=True, env=dict(env, MISSION_R2=r2))
            self.assertEqual(p.returncode, 0, p.stderr)
            self.assertEqual(p.stdout.strip(), f"api,dispatch_sweep,harness_versions,slack_sync,tick {secrets}")


if __name__ == "__main__":
    unittest.main(verbosity=1)
