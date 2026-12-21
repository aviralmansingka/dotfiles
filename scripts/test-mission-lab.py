#!/usr/bin/env python3
# Paths: nix/services/mission.nix nix/lib/bao-exec.nix nix/modules/control-plane/default.nix pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md scripts/mission-lab scripts/test-mission-lab.py

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
STRICT = os.environ.get("STRICT") == "1"
BAO = "/nix/store/00000000000000000000000000000000-bao-exec/bin/bao-exec"
MISSION = "%h/.local/bin/mission"
CONFIG = "/nix/store/00000000000000000000000000000000-mission-dispatch-commander.yaml"
PERSONA = ROOT / "pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md"

STUB = """args:
let
  lib = {
    assertMsg = pred: msg: pred || builtins.throw msg;
    optional = c: x: if c then [ x ] else [ ];
    optionalString = c: s: if c then s else "";
    concatStringsSep = builtins.concatStringsSep;
    last = l: builtins.elemAt l (builtins.length l - 1);
    init = l: builtins.genList (builtins.elemAt l) (builtins.length l - 1);
    optionalAttrs = c: s: if c then s else { };
    hasInfix = infix: s:
      let n = builtins.stringLength infix; m = builtins.stringLength s;
          go = i: i + n <= m && (builtins.substring i n s == infix || go (i + 1));
      in go 0;
    mkOption = o: o;
    types = { enum = values: { inherit values; }; path = "path"; str = "str"; bool = "bool"; listOf = t: { listOf = t; }; };
  };
  pkgs = {
    callPackage = _: _: "/nix/store/00000000000000000000000000000000-bao-exec";
    writeText = name: text: { outPath = "/nix/store/00000000000000000000000000000000-${name}"; inherit text; };
  };
  m = import @MODULE@ { inherit lib pkgs; config.fleet.mission = args; };
in {
  services = m.config.systemd.user.services;
  busOption = m.options.fleet.mission.bus;
  dispatchText = m.options.fleet.mission.dispatchConfig.default.text;
}"""


def nix() -> str | None:
    found = shutil.which("nix")
    fallback = "/nix/var/nix/profiles/default/bin/nix"
    return found or (fallback if os.access(fallback, os.X_OK) else None)


def evaluate(bus: str, repos: tuple[str, ...] = (), linear: bool = False) -> dict:
    args = json.dumps({"bus": bus, "githubRepos": list(repos), "linear": linear})
    expr = f"({STUB.replace('@MODULE@', str(ROOT / 'nix/services/mission.nix'))}) (builtins.fromJSON ''{args}'')"
    got = subprocess.run([NIX, "--extra-experimental-features", "nix-command", "eval", "--impure", "--json", "--expr", expr],
                         capture_output=True, text=True, timeout=60)
    if got.returncode != 0:
        raise AssertionError(got.stderr.strip()[-1500:])
    return json.loads(got.stdout)


NIX = nix()


class LabUnits(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if NIX is None:
            if STRICT:
                raise AssertionError("nix is not installed (STRICT=1)")
            raise unittest.SkipTest("nix is not installed")
        cls.local, cls.postgres = evaluate("local"), evaluate("postgres")
        cls.local_app, cls.postgres_app = evaluate("local", ("dotfiles", "vault")), evaluate("postgres", ("dotfiles",))

    def unit_shape(self, unit):
        svc = unit["Service"]
        self.assertEqual(svc["Restart"], "on-failure")
        self.assertGreater(unit["Unit"]["StartLimitBurst"], unit["Unit"]["StartLimitIntervalSec"] / svc["RestartSec"] + 1)
        self.assertEqual(unit["Install"]["WantedBy"], ["default.target"])
        self.assertNotIn("EnvironmentFile", svc)
        self.assertIn("%h/.local/bin/mission", unit["Unit"]["ConditionPathExists"])

    def test_local_bus_runs_the_slack_bridge_with_tokens_from_openbao(self):
        unit = self.local["services"]["mission-slack"]
        self.unit_shape(unit)
        self.assertEqual(unit["Service"]["ExecStart"], f"{BAO} host/homelab/mission-slack -- {MISSION} slack run")
        self.assertIn("BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200", unit["Service"]["Environment"])
        self.assertIn("%h/.config/mission/slack.yaml", unit["Unit"]["ConditionPathExists"])

    def test_local_bus_runs_codys_dispatcher_on_the_plain_store(self):
        unit = self.local["services"]["mission-dispatch-commander"]
        self.unit_shape(unit)
        self.assertEqual(unit["Service"]["ExecStart"], f"{MISSION} dispatch --config {CONFIG}")
        self.assertFalse(any(e.startswith("BAO_EXEC_ADDR") for e in unit["Service"]["Environment"]))

    def test_local_bus_serves_the_lab_bus_on_loopback_with_tokens_from_openbao(self):
        unit = self.local["services"]["mission-serve"]
        self.unit_shape(unit)
        self.assertEqual(unit["Service"]["ExecStart"], f"{BAO} host/homelab/mission-serve -- {MISSION} serve --listen 127.0.0.1:7298")

    def test_local_bus_publishes_the_server_on_the_tailnet_only_over_https(self):
        unit = self.local["services"]["mission-serve-tailnet"]
        self.assertIn("mission-serve.service", unit["Unit"]["After"])
        self.assertIn("tailscale serve --bg --https=7443 http://127.0.0.1:7298", unit["Service"]["ExecStart"])
        self.assertIn("tailscale serve --https=7443 off", unit["Service"]["ExecStop"])
        self.assertNotIn("funnel", unit["Service"]["ExecStart"])

    def test_the_postgres_bus_keeps_every_service_and_adds_its_credentials(self):
        self.assertEqual(sorted(self.postgres["services"]), sorted(self.local["services"]))
        want = {
            "mission-serve": f"{BAO} host/homelab/mission-serve -- {MISSION} serve --listen 127.0.0.1:7298",
            "mission-slack": f"{BAO} host/homelab/mission-slack -- {MISSION} slack run",
            "mission-dispatch-commander": f"{MISSION} dispatch --config {CONFIG}",
        }
        for name, command in want.items():
            unit = self.postgres["services"][name]
            self.unit_shape(unit)
            self.assertEqual(unit["Service"]["ExecStart"], f"{BAO} shared/mission-cloud -- {command}")

    def test_linear_turns_read_the_oauth_entry(self):
        unit = evaluate("postgres", linear=True)["services"]["mission-dispatch-commander"]
        self.assertIn(f"{BAO} shared/mission-linear -- {MISSION} dispatch", unit["Service"]["ExecStart"])

    def test_github_repos_wrap_the_dispatcher_in_the_app_entry_and_scope_its_turns(self):
        local = self.local_app["services"]["mission-dispatch-commander"]
        self.unit_shape(local)
        self.assertEqual(local["Service"]["ExecStart"], f"{BAO} shared/mission-github-app -- {MISSION} dispatch --config {CONFIG}")
        cloud = self.postgres_app["services"]["mission-dispatch-commander"]
        self.assertEqual(cloud["Service"]["ExecStart"],
                         f"{BAO} shared/mission-cloud -- {BAO} shared/mission-github-app -- {MISSION} dispatch --config {CONFIG}")
        self.assertTrue(self.local_app["dispatchText"].endswith("github:\n  repos: [dotfiles, vault]\n"))
        self.assertNotIn("github", self.local["dispatchText"])

    def test_the_local_bus_is_the_default(self):
        self.assertEqual(self.local["busOption"]["default"], "local")
        self.assertEqual(self.local["busOption"]["type"]["values"], ["local", "postgres"])

    def test_the_dispatcher_claims_the_commander_with_the_repo_persona_and_the_crew(self):
        text = self.local["dispatchText"]
        lines = text.splitlines()
        self.assertEqual(lines[0], 'claim: [commander, "captain-*", "trooper-*", "scout-*", "judge-*"]')
        self.assertEqual([line.strip() for line in lines[2:]],
                         ["actors:", "commander:", "harness: pi", "cwd: ~/dotfiles", lines[-1].strip()])
        prompt = next(line.split(": ", 1)[1] for line in lines if line.strip().startswith("prompt_file:"))
        self.assertTrue(prompt.startswith("/nix/store/") and prompt.endswith("-mission-commander.md"), prompt)
        self.assertEqual(Path(prompt).read_text(), PERSONA.read_text())

    def test_the_control_plane_imports_the_module(self):
        text = (ROOT / "nix/modules/control-plane/default.nix").read_text()
        self.assertIn("../../services/mission.nix", text)


FAKE = """#!/bin/sh
echo "$(basename "$0") $*" >> "$LOG"
case "$(basename "$0") $*" in
  *"bao-exec shared/mission-cloud -- "*) shift 2; MISSION_BUS=postgres://u:pw@db/m exec "$@" ;;
  "mission import"*"--dry-run"*) [ -z "$MOVED" ] || { echo '"code": "bus_moved"'; exit 1; }; exit "${REHEARSAL:-0}" ;;
  "mission import"*) [ -n "$MISSION_BUS" ] && exit "${IMPORT:-0}" ;;
  "mission doctor"*) [ -z "$MISSION_BUS" ] && exit "${DOCTOR:-0}" ;;
esac
"""


class LabMove(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)
        self.log = self.tmp / "log"
        for name in ("bao-exec", "mission", "systemctl", "just", "openbao-hosts", "repo/scripts/mission-cloud"):
            path = self.tmp / (name if "/" in name else f"bin/{name}")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(FAKE)
            path.chmod(0o755)
        shutil.copy(ROOT / "scripts/mission-lab", self.tmp / "repo/scripts/mission-lab")
        self.host = self.tmp / "repo/nix/hosts/homelab.nix"
        self.host.parent.mkdir(parents=True)
        self.host.write_text('{\n  fleet.mission.bus = "postgres";\n}\n')
        self.bus = self.tmp / "bus.db"
        self.bus.write_text("")

    def move(self, **env):
        base = {"PATH": f"{self.tmp}/bin:/usr/bin:/bin", "HOME": str(self.tmp), "LOG": str(self.log), "MISSION_LAB_PAUSE": "0",
                "MISSION_BIN": str(self.tmp / "bin/mission"), "MISSION_OLD_BUS": str(self.bus), "MISSION_BUS": "/stale"}
        got = subprocess.run([str(self.tmp / "repo/scripts/mission-lab"), "move"], capture_output=True, text=True, env=dict(base, **env))
        lines = self.log.read_text().splitlines() if self.log.exists() else []
        steps = [line for line in lines if not line.startswith("bao-exec")]
        return got.returncode, got.stdout + got.stderr, [" ".join(line.split()[:3]) for line in steps]

    def test_it_rehearses_stops_the_writers_copies_switches_and_checks(self):
        code, out, steps = self.move()
        self.assertEqual(code, 0, out)
        self.assertEqual(steps, ["mission-cloud remote", "mission import --from", "systemctl --user stop", "mission import --from",
                                 "just switch", "systemctl --user restart", "mission doctor"])

    def test_a_failed_rehearsal_or_an_unset_option_touches_nothing(self):
        code, out, steps = self.move(REHEARSAL="1")
        self.assertNotEqual(code, 0)
        self.assertNotIn("systemctl --user stop", steps)
        self.log.unlink()
        self.host.write_text('{\n  # fleet.mission.bus = "postgres";\n}\n')
        code, out, steps = self.move()
        self.assertIn("Nothing was moved", out)
        self.assertEqual(steps, [])

    def test_a_failed_copy_starts_the_old_services_again(self):
        code, _, steps = self.move(IMPORT="1")
        self.assertNotEqual(code, 0)
        self.assertEqual(steps[-1], "systemctl --user start")
        self.assertNotIn("just switch", steps)

    def test_a_second_run_after_the_copy_finishes_the_switch(self):
        code, out, steps = self.move(MOVED="1")
        self.assertEqual(code, 0, out)
        self.assertNotIn("systemctl --user stop", steps)
        self.assertEqual(steps[-3:], ["just switch", "systemctl --user restart", "mission doctor"])

    def test_a_bus_that_never_answers_is_reported(self):
        code, out, _ = self.move(DOCTOR="1")
        self.assertNotEqual(code, 0)
        self.assertIn("journalctl --user -u mission-serve", out)


if __name__ == "__main__":
    unittest.main(verbosity=1)
