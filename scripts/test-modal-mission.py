#!/usr/bin/env python3
# Paths: infra/modal/mission/** scripts/test-modal-mission.py
"""Offline checks for infra/modal/mission: no Modal account, no network.

The sandbox runner's script really runs under bash here, with a fake harness
and a scratch $HOME; app.py is imported with the real modal client (through
`uv run --with modal` when it is not installed) to prove the app definition
builds without credentials.
"""

import base64
import fnmatch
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


FAKE_PI = """#!/bin/sh
settings="$HOME/.pi/agent/settings.json"
ext="$HOME/.pi/agent/extensions/opengateway.ts"
[ -r "$settings" ] || { echo "no $settings" >&2; exit 11; }
[ -r "$ext" ] || { echo "no $ext" >&2; exit 12; }
[ -n "${OPENGATEWAY_API_KEY:-}" ] || { echo "no OPENGATEWAY_API_KEY" >&2; exit 13; }
env | grep -q '^MODAL_' && { echo "a Modal credential reached the harness" >&2; exit 14; }
printf 'provider=%s model=%s key=%s\\n' \
  "$(jq -r .defaultProvider "$settings")" "$(jq -r .defaultModel "$settings")" "$OPENGATEWAY_API_KEY"
grep -o 'https://[a-z.]*opengateway[a-z.]*/v1' "$ext"
grep -o 'apiKey: OPENGATEWAY_API_KEY_SPEC' "$ext"
"""


class FakeModalImage:
    def __init__(self, ops=()):
        self.ops = list(ops)

    def __getattr__(self, name):
        return lambda *args, **kwargs: FakeModalImage(self.ops + [(name, args, kwargs)])


class HarnessAuth(unittest.TestCase):
    def harness_files(self):
        fake = type(sys)("modal")
        fake.Image = type("Image", (), {"debian_slim": staticmethod(lambda **kw: FakeModalImage())})
        saved = sys.modules.get("modal")
        sys.modules["modal"] = fake
        sys.modules.pop("images", None)
        try:
            import images
        finally:
            sys.modules.pop("images", None)
            if saved is None:
                sys.modules.pop("modal", None)
            else:
                sys.modules["modal"] = saved
        return {remote: Path(local) for op, (local, remote), _ in
                ((op, args, kw) for op, args, kw in images.harness.ops if op == "add_local_file")}

    def test_modal_build_stages_the_extension_the_harness_image_copies(self):
        files = self.harness_files()
        ext = files["/root/.pi/agent/extensions/opengateway.ts"]
        self.assertEqual(ext.relative_to(APP_DIR).as_posix(), "bin/pi/opengateway.ts")
        justfile = (ROOT / "justfile").read_text()
        self.assertIn("install -D -m 0644 pi/.pi/agent/extensions/opengateway.ts {{modal_dir}}/bin/pi/opengateway.ts", justfile)
        settings = json.loads(files["/root/.pi/agent/settings.json"].read_text())
        source = (ROOT / "pi/.pi/agent/extensions/opengateway.ts").read_text()
        self.assertEqual(settings["defaultProvider"], "opengateway")
        self.assertIn('registerProvider("opengateway"', source)
        self.assertIn(f'id: "{settings["defaultModel"]}"', source)

    def test_pi_in_a_sandbox_authenticates_to_opengateway_with_the_models_secret(self):
        tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, tmp)
        home, bin_dir = tmp / "root", tmp / "bin"
        bin_dir.mkdir()
        files = self.harness_files()
        sources = {"/root/.pi/agent/extensions/opengateway.ts": ROOT / "pi/.pi/agent/extensions/opengateway.ts"}
        for remote, local in files.items():
            if remote.startswith("/root/"):
                dest = home / remote.removeprefix("/root/")
                dest.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy(sources.get(remote, local), dest)
        (bin_dir / "pi").write_text(FAKE_PI)
        (bin_dir / "pi").chmod(0o755)
        cloud = subprocess.run([sys.executable, "-c",
                                "import json, os, sys; sys.path.insert(0, sys.argv[1]); import cloud; "
                                "out, _ = cloud.plan(cloud.env_values(os.environ), os.environ); print(json.dumps(out['mission-models']))",
                                str(APP_DIR)], capture_output=True, text=True,
                               env={"PATH": os.environ["PATH"], "MISSION_BUS": "postgres://u:p@db/m", "MISSION_BUS_TOKENS": '{"ana":"t"}',
                                    "OPENGATEWAY_API_KEY": "ogw-in-sandbox", "MODAL_TOKEN_ID": "ak-1", "MODAL_TOKEN_SECRET": "as-2"})
        self.assertEqual(cloud.returncode, 0, cloud.stderr)
        models = json.loads(cloud.stdout)
        env = {"HOME": str(home), "PATH": f"{bin_dir}:{os.environ['PATH']}", **models,
               **sandbox_run.sandbox_env({"MISSION_DISPATCH_ACTOR": "ana/scout", "MISSION_PUBLIC_BUS": "https://bus.example",
                                          "MISSION_BUS_TOKENS": '{"ana":"t"}'})}
        script = sandbox_run.script(["pi", "-p", "--session", "s", "hi"], str(tmp / "work"), False)
        p = subprocess.run(["bash", "-c", script], capture_output=True, text=True, env=env)
        reply, _ = sandbox_run.split_output(p.stdout)
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual(reply.splitlines(), [
            "provider=opengateway model=deepseek/deepseek-v4.1-flash-ultrafast key=ogw-in-sandbox",
            "https://apis.opengateway.ai/v1",
            "apiKey: OPENGATEWAY_API_KEY_SPEC",
        ])


class GitHubInSandbox(unittest.TestCase):
    def harness_ops(self):
        fake = type(sys)("modal")
        fake.Image = type("Image", (), {"debian_slim": staticmethod(lambda **kw: FakeModalImage())})
        saved = sys.modules.get("modal")
        sys.modules["modal"] = fake
        sys.modules.pop("images", None)
        try:
            import images
        finally:
            sys.modules.pop("images", None)
            if saved is None:
                sys.modules.pop("modal", None)
            else:
                sys.modules["modal"] = saved
        return images.harness.ops

    def test_the_harness_image_installs_gh_and_points_git_at_the_helper(self):
        ops = self.harness_ops()
        commands = [c for op, args, _ in ops if op == "run_commands" for c in args]
        self.assertTrue(any("apt-get install -y gh" in c for c in commands), commands)
        self.assertIn("git config --system credential.https://github.com.helper mission-github", commands)
        files = {remote: Path(local) for op, (local, remote), _ in ((op, a, k) for op, a, k in ops if op == "add_local_file")}
        self.assertEqual(files["/usr/local/bin/git-credential-mission-github"], APP_DIR / "git-credential-mission-github")

    def test_git_reads_the_turn_token_through_the_helper(self):
        tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, tmp)
        bin_dir = tmp / "bin"
        bin_dir.mkdir()
        shutil.copy(APP_DIR / "git-credential-mission-github", bin_dir)
        env = {"HOME": str(tmp), "PATH": f"{bin_dir}:{os.environ['PATH']}", "GIT_CONFIG_NOSYSTEM": "1",
               "GIT_TERMINAL_PROMPT": "0", "GH_TOKEN": "ghs_turn"}
        fill = ["git", "-c", "credential.https://github.com.helper=mission-github", "credential", "fill"]
        p = subprocess.run(fill, input="protocol=https\nhost=github.com\npath=ana/dotfiles.git\n\n",
                           capture_output=True, text=True, env=env)
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertIn("username=x-access-token\npassword=ghs_turn\n", p.stdout)
        helper = str(bin_dir / "git-credential-mission-github")
        for argv, extra in (([helper, "get"], {"GH_TOKEN": ""}), ([helper, "store"], {})):
            p = subprocess.run(argv, input="protocol=https\nhost=github.com\n\n", capture_output=True, text=True, env=dict(env, **extra))
            self.assertEqual((p.returncode, p.stdout), (0, ""))


class CommanderPersona(unittest.TestCase):
    def base_ops(self):
        fake = type(sys)("modal")
        fake.Image = type("Image", (), {"debian_slim": staticmethod(lambda **kw: FakeModalImage())})
        saved = sys.modules.get("modal")
        sys.modules["modal"] = fake
        sys.modules.pop("images", None)
        try:
            import images
        finally:
            sys.modules.pop("images", None)
            if saved is None:
                sys.modules.pop("modal", None)
            else:
                sys.modules["modal"] = saved
        return images.base.ops

    def test_the_sweep_leaves_the_commander_to_the_lab_with_the_bundled_persona(self):
        text = (APP_DIR / "dispatch.yaml").read_text()
        self.assertIn("actors:\n  commander:\n    harness: elsewhere\n    prompt_file: bin/agents/mission-commander.md\n", text)
        for crew in ("captain-*", "trooper-*", "scout-*", "judge-*"):
            self.assertIn(f"\n  {crew}:\n    harness: elsewhere\n", text)
        justfile = (ROOT / "justfile").read_text()
        self.assertIn("install -D -m 0644 pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md"
                      " {{modal_dir}}/bin/agents/mission-commander.md", justfile)

    def test_the_base_image_copies_the_staged_persona(self):
        dirs = [(args, kw) for op, args, kw in self.base_ops() if op == "add_local_dir"]
        self.assertEqual(len(dirs), 1)
        (local, remote), kw = dirs[0]
        self.assertEqual(Path(local), APP_DIR)
        ignored = kw.get("ignore", [])
        self.assertFalse(any(fnmatch.fnmatch("bin/agents/mission-commander.md", p) or p == "*.md" for p in ignored), ignored)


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

    def test_sandbox_env_carries_the_turn_tokens_but_never_the_keys(self):
        granted = {"GH_TOKEN": "ghs_turn", "GITHUB_TOKEN": "ghs_turn", "MISSION_GITHUB_REPOS": "ana/dotfiles",
                   "MISSION_GITHUB_TOKEN_EXPIRES": "2026-12-21T13:00:00Z", "GIT_AUTHOR_NAME": "ana-missions[bot]",
                   "GIT_AUTHOR_EMAIL": "5+ana-missions[bot]@users.noreply.github.com", "GIT_COMMITTER_NAME": "ana-missions[bot]",
                   "GIT_COMMITTER_EMAIL": "5+ana-missions[bot]@users.noreply.github.com",
                   "LINEAR_API_KEY": "lin_oauth_turn", "LINEAR_TOKEN_EXPIRES": "2026-12-22T12:00:00Z"}
        held = {"MISSION_GITHUB_APP_ID": "4242", "MISSION_GITHUB_APP_PRIVATE_KEY": "LS0tLS1CRUdJTiBSU0E=",
                "MISSION_GITHUB_INSTALLATION_ID": "77", "MISSION_LINEAR_CLIENT_SECRET": "lin-secret",
                "MISSION_LINEAR_REFRESH_TOKEN": "lin-refresh", "MISSION_LINEAR_STATE_KEY": "state-key"}
        env = sandbox_run.sandbox_env({"MISSION_DISPATCH_ACTOR": "ana/captain", "MISSION_PUBLIC_BUS": "https://bus.example",
                                       "MISSION_BUS_TOKENS": json.dumps({"ana": "user"}), **granted, **held})
        for k, v in granted.items():
            self.assertEqual(env[k], v)
        for k, v in held.items():
            self.assertNotIn(k, env)
            self.assertNotIn(v, json.dumps(env))

    def test_a_token_that_would_expire_mid_sandbox_stops_the_turn(self):
        import datetime
        now = datetime.datetime(2026, 12, 21, 12, 0, tzinfo=datetime.timezone.utc)
        ok = {"MISSION_GITHUB_TOKEN_EXPIRES": "2026-12-21T13:00:00Z", "LINEAR_TOKEN_EXPIRES": "2026-12-22T12:00:00+00:00"}
        self.assertEqual(sandbox_run.outlives(ok, 960, now), [])
        self.assertEqual(sandbox_run.outlives({}, 960, now), [])
        late = sandbox_run.outlives(ok, 2 * 3600, now)
        self.assertEqual(len(late), 1)
        self.assertIn("MISSION_GITHUB_TOKEN_EXPIRES is 2026-12-21T13:00:00Z, before the 7200s sandbox timeout ends", late[0])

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


FAKE_MODAL = """#!/usr/bin/env python3
import json, os, stat, sys
argv = sys.argv[1:]
record = {"argv": argv}
if "--from-json" in argv:
    path = argv[argv.index("--from-json") + 1]
    record["mode"] = stat.S_IMODE(os.stat(path).st_mode)
    record["keys"] = json.load(open(path))
with open(os.environ["FAKE_MODAL_LOG"], "a") as f:
    f.write(json.dumps(record) + "\\n")
if os.environ.get("FAKE_MODAL_FAIL"):
    print("rejected:", json.dumps(record), file=sys.stderr)
    sys.exit(1)
print("Created a new secret", argv[3], "with the keys", ", ".join(record.get("keys", {})))
"""

SECRET_VALUES = {
    "MISSION_BUS": "postgres://role:pg-password-123@db.example:6432/mission?sslmode=verify-full",
    "MISSION_R2_ACCOUNT_ID": "acct-0001", "MISSION_R2_BUCKET": "mission-attachments",
    "MISSION_R2_ACCESS_KEY_ID": "r2-access-key-id", "MISSION_R2_SECRET_ACCESS_KEY": "r2-secret-access-key",
    "ANTHROPIC_API_KEY": "sk-ant-test-value", "OPENAI_API_KEY": "sk-openai-test-value",
    "MISSION_SLACK_SIGNING_SECRET": "slack-signing-secret", "MISSION_SLACK_BOT_TOKEN": "xoxb-slack-bot-token",
    "MISSION_GITHUB_APP_ID": "4242", "MISSION_GITHUB_INSTALLATION_ID": "77",
    "MISSION_GITHUB_APP_PRIVATE_KEY": "LS0tLS1CRUdJTiBSU0EgUFJJVkFURSBLRVktLS0tLQpib2R5Cg==",
    "MISSION_LINEAR_CLIENT_ID": "lin-client-id", "MISSION_LINEAR_CLIENT_SECRET": "lin-client-secret",
    "MISSION_LINEAR_REFRESH_TOKEN": "lin-refresh-token", "MISSION_LINEAR_STATE_KEY": "ab" * 32,
}


class CloudSecrets(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)
        self.config = self.tmp / "home" / ".config" / "mission"
        self.config.mkdir(parents=True)
        bin_dir = self.tmp / "bin"
        bin_dir.mkdir()
        (bin_dir / "modal").write_text(FAKE_MODAL)
        (bin_dir / "modal").chmod(0o755)
        self.log = self.tmp / "modal.log"
        self.env = {"PATH": f"{bin_dir}:{os.environ['PATH']}", "HOME": str(self.tmp / "home"),
                    "USER": "ana", "FAKE_MODAL_LOG": str(self.log), "TMPDIR": str(self.tmp)}

    def env_file(self, values, mode=0o600, name="cloud.env"):
        path = self.config / name
        path.write_text("# mission cloud\n" + "".join(f"export {k}='{v}'\n" for k, v in values.items()))
        path.chmod(mode)
        return path

    def run_secrets(self, *args, **env):
        p = subprocess.run([sys.executable, str(APP_DIR / "cloud.py"), "secrets", *args],
                           capture_output=True, text=True, env=dict(self.env, **env))
        return p.returncode, p.stdout + p.stderr

    def calls(self):
        if not self.log.exists():
            return []
        return [json.loads(line) for line in self.log.read_text().splitlines()]

    def remote_token(self):
        text = (self.config / "remote.env").read_text()
        self.assertEqual(stat_mode(self.config / "remote.env"), 0o600)
        return text.strip().removeprefix("MISSION_BUS_TOKEN=")

    def assert_no_leak(self, out, *extra):
        for value in [*SECRET_VALUES.values(), *extra]:
            if value not in ("mission-attachments", "4242", "77"):
                self.assertNotIn(value, out)

    def test_every_group_goes_through_a_private_json_file(self):
        slack_yaml = "channels:\n  general: C0123\n"
        (self.config / "slack.yaml").write_text(slack_yaml)
        self.env_file(SECRET_VALUES)
        code, out = self.run_secrets()
        self.assertEqual(code, 0, out)
        calls = self.calls()
        names = [c["argv"][3] for c in calls]
        self.assertEqual(names, ["mission-db", "mission-bus-tokens", "mission-r2", "mission-models", "mission-slack", "mission-github-app", "mission-linear"])
        token = self.remote_token()
        self.assertEqual(len(token), 64)
        for c in calls:
            self.assertEqual(c["argv"][:3], ["secret", "create", "--force"])
            self.assertEqual(c["argv"][4], "--from-json")
            self.assertEqual(c["mode"], 0o600)
            self.assertFalse(Path(c["argv"][5]).exists())
            self.assert_no_leak(" ".join(c["argv"]), token)
        keys = {c["argv"][3]: c["keys"] for c in calls}
        self.assertEqual(keys["mission-db"], {"MISSION_BUS": SECRET_VALUES["MISSION_BUS"]})
        self.assertEqual(json.loads(keys["mission-bus-tokens"]["MISSION_BUS_TOKENS"]), {"ana": token})
        self.assertEqual(sorted(keys["mission-r2"]), sorted(k for k in SECRET_VALUES if k.startswith("MISSION_R2_")))
        self.assertEqual(keys["mission-models"], {"ANTHROPIC_API_KEY": "sk-ant-test-value", "OPENAI_API_KEY": "sk-openai-test-value"})
        self.assertEqual(keys["mission-slack"]["MISSION_SLACK_CONFIG_YAML"], slack_yaml)
        self.assertEqual(keys["mission-linear"], {k: v for k, v in SECRET_VALUES.items() if k.startswith("MISSION_LINEAR_")})
        self.assert_no_leak(out, token)
        self.assertNotIn("skipped", out)

        self.log.unlink()
        code, out = self.run_secrets()
        self.assertEqual(code, 0, out)
        self.assertEqual(self.remote_token(), token)
        tokens = next(c for c in self.calls() if c["argv"][3] == "mission-bus-tokens")["keys"]
        self.assertEqual(json.loads(tokens["MISSION_BUS_TOKENS"]), {"ana": token})

    def test_only_a_database_skips_the_optional_groups_with_hints(self):
        (self.config / "remote.env").write_text("MISSION_BUS=https://old.example\nMISSION_BUS_TOKEN=old-token-value\n")
        path = self.env_file({"MISSION_BUS": SECRET_VALUES["MISSION_BUS"], "MISSION_BUS_USER": "aviral"}, name="db-only.env")
        code, out = self.run_secrets(str(path))
        self.assertEqual(code, 0, out)
        self.assertEqual([c["argv"][3] for c in self.calls()], ["mission-db", "mission-bus-tokens"])
        self.assertIn("skipped mission-r2: deploy with MISSION_R2=0", out)
        self.assertIn("skipped mission-slack: deploy with MISSION_SLACK=0", out)
        self.assertIn("skipped mission-models", out)
        tokens = json.loads(self.calls()[1]["keys"]["MISSION_BUS_TOKENS"])
        self.assertEqual(tokens, {"aviral": "old-token-value"})
        self.assertIn("MISSION_BUS=https://old.example", (self.config / "remote.env").read_text())
        self.assert_no_leak(out, "old-token-value")

    def test_the_github_app_goes_to_its_own_secret_and_never_to_models(self):
        app = {"MISSION_GITHUB_APP_ID": "4242", "MISSION_GITHUB_INSTALLATION_ID": "77",
               "MISSION_GITHUB_APP_PRIVATE_KEY": "LS0tLS1CRUdJTiBSU0EgUFJJVkFURSBLRVktLS0tLQo="}
        self.env_file({"MISSION_BUS": SECRET_VALUES["MISSION_BUS"], "ANTHROPIC_API_KEY": "sk-ant-test-value", **app})
        code, out = self.run_secrets()
        self.assertEqual(code, 0, out)
        keys = {c["argv"][3]: c["keys"] for c in self.calls()}
        self.assertEqual(keys["mission-github-app"], app)
        self.assertEqual(keys["mission-models"], {"ANTHROPIC_API_KEY": "sk-ant-test-value"})
        self.assertNotIn(app["MISSION_GITHUB_APP_PRIVATE_KEY"], out + json.dumps([c["argv"] for c in self.calls()]))

        self.log.unlink()
        self.env_file({"MISSION_BUS": SECRET_VALUES["MISSION_BUS"], "MISSION_GITHUB_APP_ID": "4242"})
        code, out = self.run_secrets()
        self.assertEqual(code, 1, out)
        self.assertIn("mission-github-app needs all of", out)
        self.assertEqual(self.calls(), [])

        self.env_file({"MISSION_BUS": SECRET_VALUES["MISSION_BUS"]})
        code, out = self.run_secrets()
        self.assertIn("skipped mission-github-app: agent turns get no GitHub token; deploy with MISSION_GITHUB=0", out)
        self.assertIn("skipped mission-linear: agent turns get no Linear token; deploy with MISSION_LINEAR=0", out)

        self.env_file({"MISSION_BUS": SECRET_VALUES["MISSION_BUS"], "MISSION_LINEAR_CLIENT_ID": "lin-client-id"})
        code, out = self.run_secrets()
        self.assertEqual(code, 1, out)
        self.assertIn("mission-linear needs all of", out)

    def test_given_tokens_leave_remote_env_alone(self):
        tokens = json.dumps({"ana": "ana-token-value", "ana/captain": "captain-token-value"})
        self.env_file({"MISSION_BUS": SECRET_VALUES["MISSION_BUS"], "MISSION_BUS_TOKENS": tokens})
        code, out = self.run_secrets()
        self.assertEqual(code, 0, out)
        self.assertEqual(self.calls()[1]["keys"], {"MISSION_BUS_TOKENS": tokens})
        self.assertFalse((self.config / "remote.env").exists())
        self.assert_no_leak(out, "ana-token-value", "captain-token-value")

    def test_refusals_call_no_modal(self):
        cases = {
            "readable by others": (dict(SECRET_VALUES), 0o640),
            "missing MISSION_R2_SECRET_ACCESS_KEY": ({k: v for k, v in SECRET_VALUES.items() if k != "MISSION_R2_SECRET_ACCESS_KEY"}, 0o600),
            "unknown key MISSION_R2_BUKET": ({**SECRET_VALUES, "MISSION_R2_BUKET": "x"}, 0o600),
            "must be the postgres:// URL": ({"MISSION_BUS": "https://bus.example"}, 0o600),
            "MISSION_BUS_TOKENS is not JSON": ({**SECRET_VALUES, "MISSION_BUS_TOKENS": "{nope"}, 0o600),
            "slack.yaml is missing": (SECRET_VALUES, 0o600),
        }
        for want, (values, mode) in cases.items():
            with self.subTest(want):
                path = self.env_file(values, mode)
                code, out = self.run_secrets(str(path))
                self.assertEqual(code, 1, out)
                self.assertIn(want, out)
                self.assertEqual(self.calls(), [])
                self.assert_no_leak(out)
                self.assertFalse((self.config / "remote.env").exists())
        inside = ROOT / "infra" / "modal" / "mission" / ".cloud-test.env"
        try:
            inside.write_text(f"MISSION_BUS={SECRET_VALUES['MISSION_BUS']}\n")
            inside.chmod(0o600)
            code, out = self.run_secrets(str(inside))
        finally:
            inside.unlink()
        self.assertEqual(code, 1)
        self.assertIn("inside the repository", out)
        code, out = self.run_secrets(str(self.tmp / "absent.env"))
        self.assertEqual(code, 1)
        self.assertIn("does not exist", out)

    def test_a_modal_failure_stops_and_is_scrubbed(self):
        self.env_file({"MISSION_BUS": SECRET_VALUES["MISSION_BUS"]})
        code, out = self.run_secrets(FAKE_MODAL_FAIL="1")
        self.assertEqual(code, 1)
        self.assertIn("modal secret create mission-db failed", out)
        self.assertIn("***", out)
        self.assertEqual(len(self.calls()), 1)
        self.assert_no_leak(out, self.remote_token())

    def test_env_mode_reads_bao_exec_values_and_keeps_control_variables_out_of_models(self):
        (self.config / "slack.yaml").write_text("channels:\n  general: C0123\n")
        tokens = json.dumps({"ana": "ana-token-value", "ana/cloud": "cloud-token-value"})
        env = {**SECRET_VALUES, "MISSION_BUS_TOKENS": tokens, "OPENGATEWAY_API_KEY": "ogw-test-value",
               "MODAL_TOKEN_ID": "ak-modal-id", "MODAL_TOKEN_SECRET": "as-modal-secret", "BAO_ADDR": "https://bao.example",
               "VAULT_API_KEY": "vault-value", "MISSION_VAULT": "/vault", "MISSION_ACTOR": "x", "SSH_AUTH_SOCK": "/tmp/agent"}
        code, out = self.run_secrets("--env", **env)
        self.assertEqual(code, 0, out)
        keys = {c["argv"][3]: c["keys"] for c in self.calls()}
        self.assertEqual(keys["mission-models"], {"ANTHROPIC_API_KEY": "sk-ant-test-value", "OPENAI_API_KEY": "sk-openai-test-value",
                                                  "OPENGATEWAY_API_KEY": "ogw-test-value"})
        self.assertEqual(keys["mission-bus-tokens"], {"MISSION_BUS_TOKENS": tokens})
        self.assertEqual(keys["mission-db"], {"MISSION_BUS": SECRET_VALUES["MISSION_BUS"]})
        self.assertFalse((self.config / "remote.env").exists())
        self.assertNotIn("remote.env", out)
        self.assert_no_leak(out, "ana-token-value", "cloud-token-value", "ogw-test-value", "as-modal-secret")
        self.assert_no_leak(json.dumps([c["argv"] for c in self.calls()]), "ana-token-value", "ogw-test-value", "as-modal-secret")

    def test_env_mode_needs_the_tokens_init_wrote(self):
        code, out = self.run_secrets("--env", MISSION_BUS=SECRET_VALUES["MISSION_BUS"])
        self.assertEqual(code, 1)
        self.assertIn("mission-cloud-init", out)
        self.assertEqual(self.calls(), [])

    def test_a_file_never_puts_control_variables_in_models(self):
        self.env_file({"MISSION_BUS": SECRET_VALUES["MISSION_BUS"], "MODAL_TOKEN_SECRET": "as-modal-secret",
                       "BAO_TOKEN": "bao-token", "OPENGATEWAY_API_KEY": "ogw-test-value"})
        code, out = self.run_secrets()
        self.assertEqual(code, 0, out)
        keys = {c["argv"][3]: c["keys"] for c in self.calls()}
        self.assertEqual(keys["mission-models"], {"OPENGATEWAY_API_KEY": "ogw-test-value"})

    def test_api_url_honours_an_override(self):
        p = subprocess.run([sys.executable, str(APP_DIR / "cloud.py"), "api-url"], capture_output=True, text=True,
                           env=dict(self.env, MISSION_API_URL="https://ws--mission-api.modal.run"))
        self.assertEqual((p.returncode, p.stdout), (0, "https://ws--mission-api.modal.run\n"))


def stat_mode(path):
    return os.stat(path).st_mode & 0o777


class AppDefinition(unittest.TestCase):
    def test_app_imports_and_registers_its_functions(self):
        probe = ("import warnings; warnings.simplefilter('ignore'); import app; "
                 "print(','.join(sorted(app.app.registered_functions)), len(app.store), len(app.github), len(app.linear))")
        try:
            import modal  # noqa: F401
            cmd = [sys.executable, "-c", probe]
        except ImportError:
            if not shutil.which("uv"):
                self.skipTest("neither the modal package nor uv is installed")
            cmd = ["uv", "run", "--quiet", "--no-project", "--with", f"modal=={MODAL_VERSION}", "python", "-c", probe]
        env = {k: v for k, v in os.environ.items() if not k.startswith(("MODAL_", "MISSION_R2", "MISSION_GITHUB", "MISSION_LINEAR"))}
        for r2, github, secrets in (("1", "1", "2 1 1"), ("0", "0", "1 0 0")):
            p = subprocess.run(cmd, cwd=APP_DIR, capture_output=True, text=True, env=dict(env, MISSION_R2=r2, MISSION_GITHUB=github, MISSION_LINEAR=github))
            self.assertEqual(p.returncode, 0, p.stderr)
            self.assertEqual(p.stdout.strip(), f"api,dispatch_sweep,harness_versions,slack_sync,tick,tracker_sync {secrets}")


if __name__ == "__main__":
    unittest.main(verbosity=1)
