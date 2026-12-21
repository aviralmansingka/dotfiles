#!/usr/bin/env python3
# Paths: nix/services/mission.nix nix/lib/bao-exec.nix nix/modules/control-plane/default.nix pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md scripts/test-mission-lab.py

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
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
    types = { enum = values: { inherit values; }; path = "path"; str = "str"; listOf = t: { listOf = t; }; };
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


def evaluate(bus: str, repos: tuple[str, ...] = ()) -> dict:
    args = json.dumps({"bus": bus, "githubRepos": list(repos)})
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
        cls.local, cls.cloud = evaluate("local"), evaluate("cloud")
        cls.local_app, cls.cloud_app = evaluate("local", ("dotfiles", "vault")), evaluate("cloud", ("dotfiles",))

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

    def test_cloud_bus_leaves_slack_to_modal_and_reads_postgres_for_cody(self):
        self.assertNotIn("mission-slack", self.cloud["services"])
        self.assertNotIn("mission-serve", self.cloud["services"])
        self.assertNotIn("mission-serve-tailnet", self.cloud["services"])
        unit = self.cloud["services"]["mission-dispatch-commander"]
        self.unit_shape(unit)
        self.assertEqual(unit["Service"]["ExecStart"], f"{BAO} shared/mission-cloud -- {MISSION} dispatch --config {CONFIG}")

    def test_github_repos_wrap_the_dispatcher_in_the_app_entry_and_scope_its_turns(self):
        local = self.local_app["services"]["mission-dispatch-commander"]
        self.unit_shape(local)
        self.assertEqual(local["Service"]["ExecStart"], f"{BAO} shared/mission-github-app -- {MISSION} dispatch --config {CONFIG}")
        cloud = self.cloud_app["services"]["mission-dispatch-commander"]
        self.assertEqual(cloud["Service"]["ExecStart"],
                         f"{BAO} shared/mission-cloud -- {BAO} shared/mission-github-app -- {MISSION} dispatch --config {CONFIG}")
        self.assertTrue(self.local_app["dispatchText"].endswith("github:\n  repos: [dotfiles, vault]\n"))
        self.assertNotIn("github", self.local["dispatchText"])

    def test_the_local_bus_is_the_default(self):
        self.assertEqual(self.local["busOption"]["default"], "local")
        self.assertEqual(self.local["busOption"]["type"]["values"], ["local", "cloud"])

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


if __name__ == "__main__":
    unittest.main(verbosity=1)
