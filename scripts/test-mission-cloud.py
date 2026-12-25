#!/usr/bin/env python3
# Paths: scripts/mission-cloud scripts/mission-lab scripts/test-mission-cloud.py infra/cloud-session/setup.sh agents/.agents/skills/missions/** justfile nix/services/openbao-host-shared.json
import base64
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts" / "mission-cloud"

FAKE_BAO_EXEC = r'''#!/usr/bin/env python3
import json, os, sys
log = os.environ["FAKE_LOG"]
with open(log, "a") as f:
    f.write(json.dumps({"bin": "bao-exec", "argv": sys.argv[1:]}) + "\n")
path, sep, cmd = sys.argv[1], sys.argv[2], sys.argv[3:]
assert sep == "--"
store = json.load(open(os.environ["FAKE_KV"]))
if path not in store:
    print(f"bao-exec: fake: {path}: not found; not running {cmd[0]}", file=sys.stderr)
    sys.exit(73)
env = dict(os.environ, **store[path])
os.execvpe(cmd[0], cmd, env)
'''

FAKE_PUT_ENV = r'''#!/usr/bin/env python3
import json, os, sys
argv = sys.argv[1:]
with open(os.environ["FAKE_LOG"], "a") as f:
    f.write(json.dumps({"bin": os.path.basename(sys.argv[0]), "argv": argv}) + "\n")
if os.path.basename(sys.argv[0]) == "ssh":
    if os.environ.get("FAKE_NO_SSH"):
        sys.exit("ssh must not be used on the lab")
    host, argv = argv[0], argv[1:]
    assert host == os.environ.get("FAKE_LAB", "homelab"), host
    if argv[0].startswith("bash -lc "):
        if os.environ.get("FAKE_SSH_EXIT"):
            sys.exit(int(os.environ["FAKE_SSH_EXIT"]))
        env = {k: v for k, v in os.environ.items() if not k.startswith("MISSION_")}
        os.execve("/bin/sh", ["sh", "-c", argv[0].replace("bash -lc", "bash -c", 1)], env)
    assert argv[0] == "openbao-hosts", argv
    argv = argv[1:]
assert argv[0] == "put-env" and len(argv) == 2, argv
fields = {}
for line in sys.stdin.read().splitlines():
    k, _, v = line.partition("=")
    fields[k] = v
store = json.load(open(os.environ["FAKE_KV"]))
store[argv[1]] = fields
json.dump(store, open(os.environ["FAKE_KV"], "w"))
print(f"wrote secret/{argv[1]} version 1 from stdin, field(s): {','.join(sorted(fields))}", file=sys.stderr)
'''

FAKE_MISSION = r'''#!/usr/bin/env python3
import json, os, sys
if sys.argv[1:] == ["linear", "login"]:
    with open(os.environ["FAKE_LOG"], "a") as f:
        f.write(json.dumps({"bin": "mission", "argv": sys.argv[1:], "client": os.environ.get("MISSION_LINEAR_CLIENT_ID"),
                            "has_secret": os.environ.get("MISSION_LINEAR_CLIENT_SECRET") == "lin-client-secret-71",
                            "leaked": [k for k in ("MISSION_LINEAR_REFRESH_TOKEN", "MISSION_LINEAR_STATE_KEY") if k in os.environ]}) + "\n")
    if os.environ.get("FAKE_LOGIN_EXIT"):
        sys.exit(int(os.environ["FAKE_LOGIN_EXIT"]))
    print(os.environ.get("FAKE_LOGIN_OUT", "MISSION_LINEAR_REFRESH_TOKEN=lin-refresh-from-login-72"))
    sys.exit(0)
sys.exit(64)
'''

ANSWERS = {
    "MISSION_BUS": "postgres://role:pg-pass-9431@db.example:6432/mission?sslmode=verify-full",
    "MISSION_R2_ACCOUNT_ID": "r2-account-77",
    "MISSION_R2_BUCKET": "mission-attachments",
    "MISSION_R2_ACCESS_KEY_ID": "r2-access-key-id-55",
    "MISSION_R2_SECRET_ACCESS_KEY": "r2-secret-access-key-66",
}
ORDER = list(ANSWERS)
APP_KEY = "-----BEGIN RSA PRIVATE KEY-----\nMIIEapp-private-key-body-1234\n-----END RSA PRIVATE KEY-----\n"
APP_KEY_B64 = base64.b64encode(APP_KEY.encode()).decode()
URL = "https://lab.tail0.ts.net:7443"


class MissionCloud(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)
        self.bin = self.tmp / "bin"
        self.bin.mkdir()
        self.lab_bin = self.tmp / "lab-bin"
        self.lab_bin.mkdir()
        for name, body in (("bao-exec", FAKE_BAO_EXEC), ("ssh", FAKE_PUT_ENV), ("mission", FAKE_MISSION)):
            self.fake(self.bin / name, body)
        self.fake(self.lab_bin / "openbao-hosts", FAKE_PUT_ENV)
        self.kv = self.tmp / "kv.json"
        self.kv.write_text("{}")
        self.log = self.tmp / "log.jsonl"
        self.config = self.tmp / "config"
        (self.config / "mission").mkdir(parents=True)
        (self.config / "mission" / "slack.yaml").write_text("channels:\n  general: C0123\n")
        self.login = self.tmp / "openbao-approle.json"
        self.login.write_text("{}")
        self.env = {"BAO_EXEC_CREDENTIAL_FILE": str(self.login), "PATH": f"{self.bin}:/usr/bin:/bin", "HOME": str(self.tmp / "home"), "USER": "ana",
                    "XDG_CONFIG_HOME": str(self.config), "FAKE_KV": str(self.kv), "FAKE_LOG": str(self.log),
                    "TMPDIR": str(self.tmp), "ANTHROPIC_API_KEY": "shell-value-must-not-leak-in"}

    def fake(self, path, body):
        path.write_text(body.replace("#!/usr/bin/env python3", f"#!{sys.executable}", 1))
        path.chmod(0o755)

    def run_script(self, *args, stdin="", **env):
        p = subprocess.run([str(SCRIPT), *args], input=stdin, capture_output=True, text=True,
                           env=dict(self.env, **env))
        return p.returncode, p.stdout, p.stderr

    def store(self):
        return json.loads(self.kv.read_text())

    def calls(self, name=None):
        if not self.log.exists():
            return []
        rows = [json.loads(line) for line in self.log.read_text().splitlines()]
        return [r for r in rows if name is None or r["bin"] == name]

    def answers(self, values):
        return "".join(values.get(k, "") + "\n" for k in ORDER)

    def secrets(self):
        return [v for k, v in ANSWERS.items() if k != "MISSION_R2_BUCKET"]

    def assert_no_leak(self, *texts):
        argv = json.dumps([c["argv"] for c in self.calls()])
        for value in self.secrets():
            for text in (argv, *texts):
                self.assertNotIn(value, text)

    def init(self, values=ANSWERS, *args, **env):
        return self.run_script("init", *args, stdin=self.answers(values), **env)

    def test_init_on_the_mac_writes_the_cloud_entry_through_ssh(self):
        code, out, err = self.init()
        self.assertEqual(code, 0, err)
        self.assertEqual(self.store()["shared/mission-cloud"], ANSWERS)
        self.assertEqual([c["argv"] for c in self.calls("ssh")], [["homelab", "openbao-hosts", "put-env", "shared/mission-cloud"]])
        self.assertIn("starting fresh", err)
        self.assert_no_leak(out, err)
        self.assertNotIn("shell-value-must-not-leak-in", self.kv.read_text())

    def test_init_on_the_lab_uses_openbao_hosts_directly(self):
        code, out, err = self.init(PATH=f"{self.lab_bin}:{self.env['PATH']}", FAKE_NO_SSH="1")
        self.assertEqual(code, 0, err)
        self.assertEqual(self.calls("ssh"), [])
        self.assertEqual([c["argv"] for c in self.calls("openbao-hosts")], [["put-env", "shared/mission-cloud"]])
        self.assertEqual(self.store()["shared/mission-cloud"], ANSWERS)

    def test_a_second_init_keeps_what_enter_skips(self):
        self.assertEqual(self.init()[0], 0)
        first = self.store()["shared/mission-cloud"]
        code, _, err = self.init({"MISSION_R2_SECRET_ACCESS_KEY": "r2-rotated-secret-12"})
        self.assertEqual(code, 0, err)
        self.assertIn("Enter keeps the current value", err)
        second = self.store()["shared/mission-cloud"]
        self.assertEqual(second, dict(first, MISSION_R2_SECRET_ACCESS_KEY="r2-rotated-secret-12"))

    def test_init_without_a_database_keeps_the_bus_on_the_lab(self):
        r2 = {k: v for k, v in ANSWERS.items() if k != "MISSION_BUS"}
        code, out, err = self.init(r2)
        self.assertEqual(code, 0, err)
        self.assertEqual(self.store()["shared/mission-cloud"], r2)

    def test_refusals_write_nothing(self):
        cases = {
            "MISSION_R2_BUCKET is required": {k: v for k, v in ANSWERS.items() if k != "MISSION_R2_BUCKET"},
            "must be the postgres:// URL": dict(ANSWERS, MISSION_BUS="https://bus.example"),
        }
        for want, values in cases.items():
            with self.subTest(want):
                code, out, err = self.init(values)
                self.assertEqual(code, 1, err)
                self.assertIn(want, err)
                self.assertEqual(self.store(), {})
                self.assert_no_leak(out, err)

    def github_app(self, *args, answers="4242\n77\n", **env):
        return self.run_script("github-app", *args, stdin=answers, **env)

    def key_file(self):
        path = self.tmp / "ana-missions.2026-12-21.private-key.pem"
        path.write_text(APP_KEY)
        return path

    def assert_no_app_leak(self, *texts):
        argv = json.dumps([c["argv"] for c in self.calls()])
        for value in (APP_KEY_B64, "app-private-key-body"):
            for text in (argv, *texts):
                self.assertNotIn(value, text)

    def test_github_app_stores_the_ids_and_the_key_from_its_file(self):
        key = self.key_file()
        code, out, err = self.github_app(str(key))
        self.assertEqual(code, 0, err)
        self.assertEqual(self.store()["shared/mission-github-app"], {
            "MISSION_GITHUB_APP_ID": "4242", "MISSION_GITHUB_INSTALLATION_ID": "77", "MISSION_GITHUB_APP_PRIVATE_KEY": APP_KEY_B64})
        self.assertEqual([c["argv"] for c in self.calls("ssh")], [["homelab", "openbao-hosts", "put-env", "shared/mission-github-app"]])
        self.assertIn(f"rm {key}", out)
        self.assert_no_app_leak(out, err)

    def test_github_app_asks_for_the_key_path_and_keeps_the_stored_key_on_enter(self):
        code, _, err = self.github_app(answers=f"4242\n77\n{self.key_file()}\n")
        self.assertEqual(code, 0, err)
        code, out, err = self.github_app(answers="\n78\n\n")
        self.assertEqual(code, 0, err)
        self.assertEqual(self.store()["shared/mission-github-app"], {
            "MISSION_GITHUB_APP_ID": "4242", "MISSION_GITHUB_INSTALLATION_ID": "78", "MISSION_GITHUB_APP_PRIVATE_KEY": APP_KEY_B64})
        self.assert_no_app_leak(out, err)

    def test_github_app_refusals_write_nothing(self):
        not_pem = self.tmp / "notes.txt"
        not_pem.write_text("hello")
        for want, args, answers in (
            ("is a number", (str(self.key_file()),), "app\n77\n"),
            ("does not exist", (str(self.tmp / "missing.pem"),), "4242\n77\n"),
            ("is not a PEM private key", (str(not_pem),), "4242\n77\n"),
            ("give the path", (), "4242\n77\n\n"),
        ):
            with self.subTest(want):
                code, out, err = self.github_app(*args, answers=answers)
                self.assertEqual(code, 1, err)
                self.assertIn(want, err)
                self.assertEqual(self.store(), {})

    def linear(self, answers="lin-client-id-70\nlin-client-secret-71\n", **env):
        return self.run_script("linear", stdin=answers, **env)

    def test_linear_logs_in_and_stores_the_client_refresh_token_and_a_state_key(self):
        code, out, err = self.linear()
        self.assertEqual(code, 0, err)
        entry = self.store()["shared/mission-linear"]
        key = entry.pop("MISSION_LINEAR_STATE_KEY")
        self.assertRegex(key, r"^[0-9a-f]{64}$")
        self.assertEqual(entry, {"MISSION_LINEAR_CLIENT_ID": "lin-client-id-70", "MISSION_LINEAR_CLIENT_SECRET": "lin-client-secret-71",
                                 "MISSION_LINEAR_REFRESH_TOKEN": "lin-refresh-from-login-72"})
        login = self.calls("mission")[0]
        self.assertEqual((login["client"], login["has_secret"], login["leaked"]), ("lin-client-id-70", True, []))
        self.assertEqual([c["argv"] for c in self.calls("ssh")], [["homelab", "openbao-hosts", "put-env", "shared/mission-linear"]])
        for value in ("lin-client-secret-71", "lin-refresh-from-login-72", key):
            self.assertNotIn(value, out + err + json.dumps([c["argv"] for c in self.calls()]))

        code, _, err = self.linear(answers="\n\n")
        self.assertEqual(code, 0, err)
        again = self.store()["shared/mission-linear"]
        self.assertEqual((again["MISSION_LINEAR_STATE_KEY"], again["MISSION_LINEAR_CLIENT_SECRET"]), (key, "lin-client-secret-71"))
        self.assertEqual(self.calls("mission")[-1]["leaked"], [])

    def test_the_app_logins_work_on_a_device_with_no_openbao_login(self):
        self.login.unlink()
        for name, (code, out, err) in {"shared/mission-linear": self.linear(), "shared/mission-github-app": self.github_app(str(self.key_file()))}.items():
            with self.subTest(name):
                self.assertEqual(code, 0, err)
                self.assertIn("no OpenBao login on this device", err)
                self.assertIn(name, self.store())
        self.assertEqual(self.calls("bao-exec"), [])

    def test_a_failed_linear_login_writes_nothing(self):
        for env in ({"FAKE_LOGIN_EXIT": "1"}, {"FAKE_LOGIN_OUT": "nothing useful"}):
            with self.subTest(env):
                code, out, err = self.linear(**env)
                self.assertEqual(code, 1, err)
                self.assertIn("nothing was written", err)
                self.assertEqual(self.store(), {})

    def test_remote_writes_a_private_remote_env_from_the_client_entry(self):
        store = {"shared/mission": {"MISSION_BUS_URL": URL, "MISSION_BUS_TOKEN": "user-token-value-31"}}
        self.kv.write_text(json.dumps(store))
        code, out, err = self.run_script("remote")
        self.assertEqual(code, 0, err)
        path = self.config / "mission" / "remote.env"
        self.assertEqual(path.read_text(), f"MISSION_BUS={URL}\nMISSION_BUS_TOKEN=user-token-value-31\n")
        self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
        self.assertEqual(stat.S_IMODE(path.parent.stat().st_mode), 0o700)
        self.assertEqual(sorted(p.name for p in path.parent.iterdir()), ["remote.env", "slack.yaml"])
        self.assertNotIn("user-token-value-31", out + err + json.dumps([c["argv"] for c in self.calls()]))
        self.assertIn(URL, out)

    def test_remote_carries_the_bus_user_for_a_machine_whose_login_differs(self):
        store = {"shared/mission": {"MISSION_BUS_URL": URL, "MISSION_BUS_TOKEN": "user-token-value-31", "MISSION_USER": "ana"}}
        self.kv.write_text(json.dumps(store))
        code, _, err = self.run_script("remote", USER="laptop-login")
        self.assertEqual(code, 0, err)
        self.assertEqual((self.config / "mission" / "remote.env").read_text(),
                         f"MISSION_BUS={URL}\nMISSION_BUS_TOKEN=user-token-value-31\nMISSION_USER=ana\n")

    def test_remote_without_an_openbao_login_reads_the_client_entry_over_ssh(self):
        self.login.unlink()
        store = {"shared/mission": {"MISSION_BUS_URL": URL, "MISSION_BUS_TOKEN": "user-token-value-31", "MISSION_USER": "ana"}}
        self.kv.write_text(json.dumps(store))
        code, out, err = self.run_script("remote", MISSION_BUS_TOKEN="stale-shell-token", FAKE_LAB="lab2", MISSION_LAB_HOST="lab2")
        self.assertEqual(code, 0, err)
        path = self.config / "mission" / "remote.env"
        self.assertEqual(path.read_text(), f"MISSION_BUS={URL}\nMISSION_BUS_TOKEN=user-token-value-31\nMISSION_USER=ana\n")
        self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
        self.assertEqual(len(self.calls("ssh")), 1)
        self.assertNotIn("user-token-value-31", out + err + json.dumps([c["argv"] for c in self.calls()]))

    def test_remote_keeps_the_old_remote_env_when_the_lab_cannot_answer(self):
        self.login.unlink()
        path = self.config / "mission" / "remote.env"
        path.write_text("MISSION_BUS=https://old.example\n")
        for env in ({"FAKE_SSH_EXIT": "255"}, {}):
            with self.subTest(env):
                code, _, err = self.run_script("remote", **env)
                self.assertEqual(code, 1, err)
                self.assertIn("nothing was written", err)
                self.assertEqual(path.read_text(), "MISSION_BUS=https://old.example\n")

    def test_remote_with_a_login_never_uses_ssh(self):
        self.kv.write_text(json.dumps({"shared/mission": {"MISSION_BUS_URL": URL, "MISSION_BUS_TOKEN": "t"}}))
        self.assertEqual(self.run_script("remote", FAKE_NO_SSH="1")[0], 0)
        self.assertEqual(self.calls("ssh"), [])

    def test_remote_without_the_client_entry_writes_nothing(self):
        code, _, err = self.run_script("remote")
        self.assertEqual(code, 73)
        self.assertIn("shared/mission", err)
        self.assertFalse((self.config / "mission" / "remote.env").exists())

    def test_recipes_and_grants(self):
        justfile = (ROOT / "justfile").read_text()
        for recipe, line in {"mission-cloud-init": "scripts/mission-cloud init", "mission-remote": "scripts/mission-cloud remote",
                             "mission-lab-init": "scripts/mission-lab init"}.items():
            self.assertRegex(justfile, rf"(?m)^{recipe}\b.*:.*\n(    .*\n)*    .*{re.escape(line)}")
        grants = json.loads((ROOT / "nix" / "services" / "openbao-host-shared.json").read_text())
        self.assertEqual(sorted(h for h, paths in grants.items() if "shared/mission-cloud" in paths), ["homelab", "macbook"])
        self.assertEqual(sorted(h for h, paths in grants.items() if "shared/mission" in paths), ["devbox", "homelab", "macbook"])
        self.assertEqual(sorted(h for h, paths in grants.items() if "shared/mission-github-app" in paths), ["homelab", "macbook"])
        self.assertEqual(sorted(h for h, paths in grants.items() if "shared/mission-linear" in paths), ["homelab", "macbook"])
        self.assertRegex(justfile, r"(?m)^mission-cloud-linear\b.*:.*\n    .*scripts/mission-cloud linear")
        self.assertRegex(justfile, r"(?m)^mission-cloud-github-app\b.*:.*\n    scripts/mission-cloud github-app")


LAB = ROOT / "scripts" / "mission-lab"
FAKE_TAILSCALE = """#!/bin/sh
[ "$1 $2" = "status --json" ] || exit 9
echo '{"Self": {"DNSName": "lab.tail0.ts.net."}}'
"""
FAKE_SYSTEMCTL = """#!/bin/sh
echo "$*" >> "$FAKE_SYSTEMCTL_LOG"
"""


class MissionLab(unittest.TestCase):
    fake, store, calls = MissionCloud.fake, MissionCloud.store, MissionCloud.calls

    def setUp(self):
        MissionCloud.setUp(self)
        self.fake(self.lab_bin / "tailscale", FAKE_TAILSCALE)
        self.fake(self.lab_bin / "systemctl", FAKE_SYSTEMCTL)
        self.env["PATH"] = f"{self.lab_bin}:/usr/bin:/bin"
        self.env["FAKE_SYSTEMCTL_LOG"] = str(self.tmp / "systemctl.log")

    def lab(self, *args, **env):
        p = subprocess.run([str(LAB), *args], capture_output=True, text=True, env=dict(self.env, **env))
        return p.returncode, p.stdout, p.stderr

    def test_init_serves_the_lab_bus_on_the_tailnet_and_publishes_the_client_entry(self):
        code, out, err = self.lab("init")
        self.assertEqual(code, 0, err)
        tokens = json.loads(self.store()["host/homelab/mission-serve"]["MISSION_BUS_TOKENS"])
        self.assertEqual(sorted(tokens), ["ana", "ana/commander"])
        self.assertTrue(all(re.fullmatch(r"[0-9a-f]{64}", t) for t in tokens.values()))
        self.assertNotEqual(tokens["ana"], tokens["ana/commander"])
        self.assertEqual(self.store()["shared/mission"], {"MISSION_BUS_URL": "https://lab.tail0.ts.net:7443",
                                                          "MISSION_BUS_TOKEN": tokens["ana"], "MISSION_USER": "ana"})
        self.assertEqual((self.tmp / "systemctl.log").read_text(), "--user try-restart mission-serve.service\n")
        self.assertIn("https://lab.tail0.ts.net:7443", out)
        argv = json.dumps([c["argv"] for c in self.calls()])
        for token in tokens.values():
            self.assertNotIn(token, out + err + argv)

    def test_a_second_init_rotates_the_tokens(self):
        self.assertEqual(self.lab("init")[0], 0)
        first = self.store()["shared/mission"]["MISSION_BUS_TOKEN"]
        self.assertEqual(self.lab("init")[0], 0)
        self.assertNotEqual(self.store()["shared/mission"]["MISSION_BUS_TOKEN"], first)

    def test_off_the_lab_or_with_a_bad_user_it_writes_nothing(self):
        code, _, err = self.lab("init", PATH=f"{self.bin}:/usr/bin:/bin")
        self.assertNotEqual(code, 0)
        self.assertIn("openbao-hosts", err)
        code, _, err = self.lab("init", USER="", MISSION_BUS_USER="")
        self.assertNotEqual(code, 0)
        self.assertEqual(self.lab("init", "extra")[0], 64)
        self.assertEqual(self.store(), {})


SETUP = ROOT / "infra" / "cloud-session" / "setup.sh"

FAKE_GO = """#!/bin/sh
[ "$GOTOOLCHAIN" = auto ] || { echo "GOTOOLCHAIN=$GOTOOLCHAIN" >&2; exit 9; }
[ "$1" = build ] || exit 8
while [ "$#" -gt 0 ]; do [ "$1" = -o ] && out="$2"; shift; done
printf '#!/bin/sh\\necho "mission from %s"\\n' "$(pwd)" > "$out"
"""

FAKE_GIT = """#!/bin/sh
echo "git $*" >> "$FAKE_LOG"
[ "$1" = clone ] || exit 0
for last; do :; done
mkdir -p "$last/.git" "$last/go/mission" "$last/agents/.agents/skills"
cp -R "$FAKE_REPO/agents/.agents/skills/missions" "$last/agents/.agents/skills/"
"""


class CloudSessionSetup(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)
        fakes = self.tmp / "fakes"
        fakes.mkdir()
        for name, body in (("go", FAKE_GO), ("git", FAKE_GIT)):
            (fakes / name).write_text(body)
            (fakes / name).chmod(0o755)
        self.bin = self.tmp / "usr-local-bin"
        self.bin.mkdir()
        self.home = self.tmp / "root"
        self.log = self.tmp / "git.log"
        self.env = {"PATH": f"{fakes}:/usr/bin:/bin", "HOME": str(self.home), "FAKE_REPO": str(ROOT), "FAKE_LOG": str(self.log),
                    "MISSION_SETUP_BIN_DIR": str(self.bin), "MISSION_SETUP_SRC": str(self.tmp / "opt" / "dotfiles")}

    def run_setup(self, cwd):
        return subprocess.run(["bash", str(SETUP)], cwd=cwd, capture_output=True, text=True, env=self.env)

    def assert_installed(self, src):
        p = subprocess.run([str(self.bin / "mission")], capture_output=True, text=True)
        self.assertEqual(p.stdout, f"mission from {src}/go/mission\n")
        skill = self.home / ".claude" / "skills" / "missions"
        self.assertEqual(sorted(x.name for x in skill.iterdir()),
                         sorted(x.name for x in (ROOT / "agents/.agents/skills/missions").iterdir()))
        self.assertEqual((skill / "SKILL.md").read_text(), (ROOT / "agents/.agents/skills/missions/SKILL.md").read_text())

    def test_it_builds_from_the_checkout_beside_it(self):
        work = self.tmp / "work"
        work.mkdir()
        (work / "dotfiles").symlink_to(ROOT)
        p = self.run_setup(work)
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assert_installed(work / "dotfiles")
        self.assertFalse(self.log.exists())

    def test_with_no_checkout_it_clones_the_public_repo_and_reruns_cleanly(self):
        empty = self.tmp / "empty"
        empty.mkdir()
        for _ in range(2):
            p = self.run_setup(empty)
            self.assertEqual(p.returncode, 0, p.stderr)
            self.assert_installed(self.tmp / "opt" / "dotfiles")
        log = self.log.read_text().splitlines()
        self.assertEqual(log[0], f"git clone --depth 1 https://github.com/aviralmansingka/dotfiles {self.tmp}/opt/dotfiles")
        self.assertTrue(log[1].startswith("git -C ") and "fetch" in log[1])

    def test_it_fits_an_environment_setup_script(self):
        text = SETUP.read_text()
        self.assertLessEqual(len(text.splitlines()), 100)
        self.assertTrue(all(len(line.encode()) <= 200 for line in text.splitlines()))
        self.assertTrue(text.isascii())
        self.assertNotIn("\r", text)
        self.assertNotRegex(text, r"(?i)token|secret|password|api_key")


if __name__ == "__main__":
    unittest.main(verbosity=1)
