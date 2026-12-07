#!/usr/bin/env python3
# Paths: rataflow/** agents/.agents/skills/visualize/** agents/.agents/skills/artifact/** install.sh nix/** scripts/test-rataflow.py
"""rataflow-view suite — packaging, spec schema, and wiring checks for the
live node-graph viewer (crate `rataflow/`, ratatui skill
`agents/.agents/skills/visualize/`, vendored HTML skill
`agents/.agents/skills/artifact/`).

Offline and deterministic: no network, no $HOME mutation, no sleeps. Each
check prints PASS, FAIL, or SKIP with the reason, plus per-check and total
run times. The script exits non-zero when any check fails. See
docs/ci-tests/rataflow.md for scope and known gaps.

Behavior lives in the Rust crate (spec parsing, graph building, headless
rendering, flow-dot animation) and is covered by `cargo test`; this suite
covers what an offline runner can verify: the manifest, the lockfile, the
example specs, the skill's documented spec block, and the
install/gitignore wiring.

Dual mode: TOML checks need python 3.11+ `tomllib` and SKIP with a notice
on older interpreters (local macs ship 3.9); they FAIL under STRICT=1 (CI
runners ship 3.12). `RATAFLOW_BUILD=1` opts in to the cargo tests as a
local pre-merge gate — a fresh `cargo test` needs the crates.io registry
cache, so it is never part of offline CI (same pattern as TF_VALIDATE for
terraform).
"""

import json
import os
import re
import subprocess
import sys
import time
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent
STRICT = os.environ.get("STRICT") == "1"
BUILD = os.environ.get("RATAFLOW_BUILD") == "1"

try:
    import tomllib  # python 3.11+
except ImportError:  # python 3.9/3.10 (local macs)
    tomllib = None

# Spec schema, mirrored from rataflow/src/lib.rs (the Rust code is the
# source of truth for behavior; this mirror exists to validate the examples
# and the skill's documented block against drift).
ALLOWED_TOP = {"direction", "theme", "nodes", "edges", "layers", "trunks", "diagrams"}
# One diagram of the multi-diagram canvas form: several named, described graphs
# drawn as sections of one canvas (`diagrams` replaces the top-level graph).
ALLOWED_DIAGRAM = {
    "id", "title", "description", "direction", "nodes", "edges", "layers", "trunks",
    "containers",
}
ALLOWED_NODE = {"id", "label", "group", "focus"}
ALLOWED_CONTAINER = {"label", "members"}
ALLOWED_EDGE = {"from", "to", "label", "flow", "dots", "style", "duration_ms", "timing", "label_slot"}
ALLOWED_TRUNK = {"id", "label", "from", "to", "branches"}
DIRECTIONS = {"tb", "lr"}
THEMES = {"gruvbox", "dark", "light"}
DOT_CHOICES = {0, 1}
EDGE_STYLES = {"solid", "dashed"}
TIMING_MODES = {"constant", "same-arrival"}

RESULTS = []


def record(name, ok, reason=""):
    RESULTS.append((name, ok, reason))
    label = "PASS" if ok is True else "FAIL" if ok is False else "SKIP"
    suffix = f" — {reason}" if reason else ""
    print(f"{label} {name}{suffix}")


def validate_spec(doc):
    """Return a list of schema problems for a parsed spec document.

    Two forms: a single graph (`nodes`/`edges` at the top level), or a canvas of
    named diagrams (`{"diagrams": [{id, title, description, nodes, edges}]}`).
    The description is optional in the Rust schema, but the eval validator
    requires it per diagram: a reader navigates a large canvas by those
    headings, so a described canvas is the documented form, not a nicety.
    """
    if not isinstance(doc, dict):
        return ["spec is not a JSON object"]
    unknown = set(doc) - ALLOWED_TOP
    problems = [f"unknown top-level field(s): {sorted(unknown)}"] if unknown else []
    diagrams = doc.get("diagrams")
    if diagrams is None:
        return problems + validate_graph(doc)
    if doc.get("theme", "gruvbox") not in THEMES:
        problems.append(f"bad theme {doc.get('theme')!r}")
    if not isinstance(diagrams, list) or not diagrams:
        return problems + ["diagrams must be a non-empty list"]
    if doc.get("nodes") or doc.get("edges"):
        problems.append("diagrams is mutually exclusive with top-level nodes/edges")
    seen_ids = set()
    for index, diagram in enumerate(diagrams):
        where = f"diagram {index}"
        if not isinstance(diagram, dict):
            problems.append(f"{where} is not an object")
            continue
        unknown_keys = set(diagram) - ALLOWED_DIAGRAM
        if unknown_keys:
            problems.append(f"{where} has unknown field(s): {sorted(unknown_keys)}")
        if not str(diagram.get("id", "")).strip():
            problems.append(f"{where} has an empty id")
            continue
        where = f"diagram {diagram['id']}"
        if diagram["id"] in seen_ids:
            problems.append(f"duplicate diagram id {diagram['id']}")
        seen_ids.add(diagram["id"])
        if not str(diagram.get("title", "")).strip():
            problems.append(f"{where} has an empty title")
        description = diagram.get("description")
        if description is not None and not str(description).strip():
            problems.append(f"{where} description is empty")
        problems += [
            f"{where}: {problem}"
            for problem in validate_containers(diagram, diagram.get("nodes", []))
        ]
        problems += [f"{where}: {problem}" for problem in validate_graph(diagram)]
    return problems


def validate_containers(diagram, nodes):
    """Check a diagram's container boxes against its own node ids.

    Nodes are optional in the spec (every edge endpoint becomes a node), so a
    member may name an endpoint that was never declared.
    """
    containers = diagram.get("containers")
    if containers is None:
        return []
    if not isinstance(containers, list) or not containers:
        return ["containers must be a non-empty list"]
    node_ids = {
        node.get("id") for node in nodes if isinstance(node, dict) and "id" in node
    }
    for edge in diagram.get("edges") or []:
        if isinstance(edge, dict):
            node_ids |= {edge.get("from"), edge.get("to")}
    problems = []
    for index, container in enumerate(containers):
        if not isinstance(container, dict) or set(container) - ALLOWED_CONTAINER:
            problems.append(f"container {index} is malformed")
            continue
        if not str(container.get("label", "")).strip():
            problems.append(f"container {index} has an empty label")
        members = container.get("members")
        if not isinstance(members, list) or not members:
            problems.append(f"container {index} needs at least one member")
            continue
        for member in members:
            if member not in node_ids:
                problems.append(
                    f"container {index} member {member} is not a node of this diagram"
                )
    return problems


def validate_graph(doc):
    """Schema problems for one graph: a top-level spec or one canvas diagram."""
    problems = []
    if doc.get("direction", "tb") not in DIRECTIONS:
        problems.append(f"bad direction {doc.get('direction')!r}")
    if doc.get("theme", "gruvbox") not in THEMES:
        problems.append(f"bad theme {doc.get('theme')!r}")
    nodes = doc.get("nodes", [])
    if not isinstance(nodes, list):
        problems.append("nodes is not a list")
        nodes = []
    seen = set()
    for index, node in enumerate(nodes):
        if not isinstance(node, dict) or set(node) - ALLOWED_NODE or "id" not in node:
            problems.append(f"node {index} is malformed")
            continue
        if not str(node["id"]).strip():
            problems.append(f"node {index} has an empty id")
        group = node.get("group")
        if group is not None and (not isinstance(group, str) or not group.strip()):
            problems.append(f"node {index} group must be a non-empty string")
        focus = node.get("focus")
        if focus is not None and not isinstance(focus, bool):
            problems.append(f"node {index} focus must be true or false")
        if node["id"] in seen:
            problems.append(f"duplicate node id {node['id']}")
        seen.add(node["id"])
    layers = doc.get("layers")
    if layers is not None:
        if not isinstance(layers, list) or not all(
            isinstance(layer, list) and all(isinstance(slot, str) for slot in layer)
            for layer in layers
        ):
            problems.append("layers must be a list of lists of strings")
        else:
            placed = [slot for layer in layers for slot in layer if slot]
            if len(placed) != len(set(placed)):
                problems.append("a node appears in more than one layer slot")
    edges = doc.get("edges")
    if not isinstance(edges, list) or not edges:
        problems.append("edges is missing or empty")
        edges = []
    for index, edge in enumerate(edges):
        if not isinstance(edge, dict) or set(edge) - ALLOWED_EDGE or not {
            "from",
            "to",
        } <= set(edge):
            problems.append(f"edge {index} is malformed")
            continue
        if not str(edge["from"]).strip() or not str(edge["to"]).strip():
            problems.append(f"edge {index} has an empty endpoint")
        flow = edge.get("flow")
        # bool first: in Python, bool is an int subclass.
        if flow is not None and not (
            isinstance(flow, bool)
            or (isinstance(flow, (int, float)) and flow > 0)
        ):
            problems.append(
                f"edge {index} flow must be true or a positive number"
            )
        dots = edge.get("dots")
        if dots is not None and (isinstance(dots, bool) or dots not in DOT_CHOICES):
            problems.append(f"edge {index} dots must be 0 or 1")
        style = edge.get("style")
        if style is not None and style not in EDGE_STYLES:
            problems.append(f"edge {index} style must be solid or dashed")
        duration = edge.get("duration_ms")
        timing = edge.get("timing")
        if timing is not None and timing not in TIMING_MODES:
            problems.append(f"edge {index} timing must be constant or same-arrival")
        if timing == "same-arrival" and flow is not True:
            problems.append(
                f"edge {index} timing same-arrival needs flow true and rejects a numeric flow"
            )
        if duration is not None:
            if isinstance(duration, bool) or not isinstance(duration, int) or duration <= 0:
                problems.append(
                    f"edge {index} duration_ms must be a positive whole number"
                )
            elif timing != "same-arrival" or flow is not True:
                problems.append(
                    f"edge {index} duration_ms is valid only with timing same-arrival and flow true"
                )
    problems += validate_trunks(doc, seen)
    return problems


def validate_trunks(doc, node_ids):
    """Check the optional trunk declarations against node ids and each other."""
    problems = []
    trunks = doc.get("trunks")
    if trunks is None:
        return problems
    if not isinstance(trunks, list):
        return ["trunks is not a list"]
    seen = set()
    for index, trunk in enumerate(trunks):
        if not isinstance(trunk, dict) or set(trunk) - ALLOWED_TRUNK:
            problems.append(f"trunk {index} is malformed")
            continue
        missing = {"id", "from", "to", "branches"} - set(trunk)
        if missing:
            problems.append(f"trunk {index} is missing {sorted(missing)}")
            continue
        if trunk["id"] in seen:
            problems.append(f"duplicate trunk id {trunk['id']}")
        seen.add(trunk["id"])
        endpoints = {trunk["from"], trunk["to"]}
        if trunk["from"] == trunk["to"]:
            problems.append(f"trunk {index} has the same from and to")
        branches = trunk["branches"]
        if not isinstance(branches, list) or not branches:
            problems.append(f"trunk {index} needs at least one branch")
            continue
        if len(branches) != len(set(branches)):
            problems.append(f"trunk {index} repeats a branch")
        for branch in branches:
            if branch in endpoints:
                problems.append(f"trunk {index} branch {branch} is an endpoint")
            if branch not in node_ids:
                problems.append(f"trunk {index} branch {branch} is not a node")
        for endpoint in endpoints:
            if endpoint not in node_ids:
                problems.append(f"trunk {index} endpoint {endpoint} is not a node")
    return problems


def example_paths():
    """Every example spec shipped in rataflow/examples/, sorted."""
    root = REPO / "rataflow" / "examples"
    return sorted(root.glob("*.json"))


def check_example_spec():
    """Every example in rataflow/examples/ parses and validates."""
    problems = []
    for path in example_paths():
        rel = path.relative_to(REPO)
        try:
            doc = json.loads(path.read_text())
        except Exception as exc:  # noqa: BLE001
            problems.append(f"{rel}: does not parse as JSON: {exc}")
            continue
        problems += [f"{rel}: {p}" for p in validate_spec(doc)]
    return (not problems), problems


def skill_spec_blocks():
    """Extract every ```json spec block from the skill's SKILL.md."""
    rel = "agents/.agents/skills/visualize/SKILL.md"
    text = (REPO / rel).read_text()
    blocks = re.findall(r"```json\n(.*?)```", text, re.DOTALL)
    if not blocks:
        return [], f"{rel}: no ```json spec block found"
    return blocks, None


def check_skill_spec_block():
    blocks, error = skill_spec_blocks()
    if error:
        return False, [error]
    problems = []
    for index, block in enumerate(blocks):
        try:
            doc = json.loads(block)
        except Exception as exc:  # noqa: BLE001
            problems.append(f"skill spec block {index} does not parse as JSON: {exc}")
            continue
        problems += [f"skill spec block {index}: {p}" for p in validate_spec(doc)]
    return (not problems), problems


def check_skill_frontmatter():
    rel = "agents/.agents/skills/visualize/SKILL.md"
    path = REPO / rel
    if not path.exists():
        return False, [f"{rel}: missing"]
    text = path.read_text()
    block = re.match(r"^---\n(.*?)\n---\n", text, re.DOTALL)
    if not block:
        return False, [f"{rel}: no frontmatter block"]
    name = re.search(r"^name:\s*(\S+)", block.group(1), re.MULTILINE)
    description = re.search(r"^description:\s*(.+)$", block.group(1), re.MULTILINE)
    problems = []
    if not name or name.group(1) != "visualize":
        problems.append(f"{rel}: frontmatter name is not 'visualize'")
    if not description or not description.group(1).strip():
        problems.append(f"{rel}: frontmatter description is missing")
    return (not problems), problems


def check_cargo_manifest():
    if tomllib is None:
        return None, ["tomllib unavailable (python < 3.11)"]
    rel = "rataflow/Cargo.toml"
    try:
        with (REPO / rel).open("rb") as fh:
            manifest = tomllib.load(fh)
    except Exception as exc:  # noqa: BLE001
        return False, [f"{rel}: does not parse as TOML: {exc}"]
    problems = []
    package = manifest.get("package", {})
    if package.get("name") != "rataflow-view":
        problems.append(f"{rel}: package name is {package.get('name')!r}")
    deps = manifest.get("dependencies", {})
    for dep in ("rataflow", "ratatui", "serde", "serde_json", "anyhow"):
        if dep not in deps:
            problems.append(f"{rel}: dependency {dep} missing")
    if package.get("edition") != "2024":
        problems.append(f"{rel}: edition is {package.get('edition')!r}, expected 2024")
    return (not problems), [f"{rel}: {p}" for p in problems]


def check_cargo_lock():
    if tomllib is None:
        return None, ["tomllib unavailable (python < 3.11)"]
    rel = "rataflow/Cargo.lock"
    try:
        with (REPO / rel).open("rb") as fh:
            lock = tomllib.load(fh)
    except Exception as exc:  # noqa: BLE001
        return False, [f"{rel}: does not parse as TOML: {exc}"]
    pins = {pkg.get("name"): pkg.get("version") for pkg in lock.get("package", [])}
    problems = []
    if not pins.get("rataflow", "").startswith("0.1."):
        problems.append(f"{rel}: rataflow pinned at {pins.get('rataflow')!r}")
    if not pins.get("ratatui", "").startswith("0.30."):
        problems.append(f"{rel}: ratatui pinned at {pins.get('ratatui')!r}")
    return (not problems), [f"{rel}: {p}" for p in problems]


def check_install_wiring():
    """The binary is owned by the flake, not by install.sh.

    S03 moved every package install out of install.sh: it bootstraps Nix and
    links nothing (the profile does). The crate therefore has to be built by the flake, through a
    derivation that points at the in-repo source, and install.sh must not carry
    a cargo install line again.
    """
    pkg = "nix/pkgs/rataflow-view.nix"
    if not (REPO / pkg).is_file():
        return False, [f"{pkg}: missing"]
    text = (REPO / pkg).read_text()
    problems = []
    if "buildRustPackage" not in text:
        problems.append(f"{pkg}: does not use buildRustPackage")
    # The crate is a tracked directory in the flake's own tree and reaches the
    # derivation as `rataflowSrc`, because a module cannot reach outside the
    # flake. A `path:` input was rejected: Nix rewrote the lock entry for it on
    # every evaluation, so flake.lock was not stable.
    if "rataflowSrc" not in text:
        problems.append(f"{pkg}: src does not take the rataflow flake input")
    flake = (REPO / "flake.nix").read_text()
    if "rataflowSrc = ./rataflow" not in flake:
        problems.append("flake.nix: does not hand rataflowSrc = ./rataflow to the fleet module")
    fleet = (REPO / "nix/lib/fleet.nix").read_text()
    if "rataflowSrc," not in fleet:
        problems.append("nix/lib/fleet.nix: does not take the rataflowSrc argument")
    shared = (REPO / "nix/modules/core/default.nix").read_text()
    if "rataflow-view" not in shared:
        problems.append("nix/modules/core/default.nix: does not install rataflow-view")
    install = (REPO / "install.sh").read_text()
    if "cargo install" in install:
        problems.append("install.sh: carries a cargo install step again")
    return (not problems), problems


def check_gitignore_target():
    rel = ".gitignore"
    text = (REPO / rel).read_text()
    if "/rataflow/target/" not in text:
        return False, [f"{rel}: does not ignore /rataflow/target/"]
    return True, []


def check_artifact_customization():
    """The vendored artifact skill must keep its local customizations: the
    visualize/rataflow default routing and the terminal-browser open step.
    A plain re-vendor from upstream silently drops them — this check
    catches that."""
    rel = "agents/.agents/skills/artifact/SKILL.md"
    path = REPO / rel
    if not path.exists():
        return False, [f"{rel}: missing"]
    text = path.read_text()
    problems = []
    name = re.search(r"^name:\s*(\S+)", text, re.MULTILINE)
    if not name or name.group(1) != "artifact":
        problems.append(f"{rel}: frontmatter name is not 'artifact'")
    if "## Pick the surface first" not in text:
        problems.append(f"{rel}: routing section 'Pick the surface first' missing")
    if "rataflow-view" not in text or "`visualize` skill" not in text:
        problems.append(f"{rel}: visualize/rataflow default routing missing")
    if "terminal-browser open" not in text:
        problems.append(f"{rel}: terminal-browser open step missing")
    if "careerhackeralex/visualize" not in text:
        problems.append(f"{rel}: upstream provenance line missing")
    return (not problems), problems


def check_cargo_tests():
    if not BUILD:
        return None, [
            "RATAFLOW_BUILD not set — cargo tests are the opt-in local gate"
        ]
    if subprocess.run(["cargo", "--version"], capture_output=True).returncode != 0:
        return False, ["RATAFLOW_BUILD=1 but cargo is not on PATH"]
    proc = subprocess.run(
        ["cargo", "test", "--offline"],
        cwd=REPO / "rataflow",
        capture_output=True,
        text=True,
        timeout=240,
    )
    if proc.returncode != 0:
        tail = (proc.stdout + proc.stderr).strip().splitlines()[-5:]
        return False, ["cargo test --offline failed: " + " | ".join(tail)]
    return True, []


def main():
    started = time.monotonic()
    checks = [
        ("example spec schema", check_example_spec),
        ("skill spec block schema", check_skill_spec_block),
        ("skill frontmatter", check_skill_frontmatter),
        ("cargo manifest", check_cargo_manifest),
        ("cargo lockfile", check_cargo_lock),
        ("install.sh wiring", check_install_wiring),
        (".gitignore target/", check_gitignore_target),
        ("artifact customization", check_artifact_customization),
        ("cargo tests (opt-in)", check_cargo_tests),
    ]
    for name, fn in checks:
        began = time.monotonic()
        ok, problems = fn()
        record(name, ok, "; ".join(problems) if problems else "")
        if ok is None and STRICT and name != "cargo tests (opt-in)":
            # A SKIP that is only allowed because a tool is missing becomes
            # a failure under STRICT (CI), mirroring the repo's dual mode.
            RESULTS[-1] = (name, False, f"SKIP not allowed under STRICT=1: {problems}")
    elapsed = time.monotonic() - started
    failed = [r for r in RESULTS if r[1] is False]
    print(f"\n{len(RESULTS) - len(failed)}/{len(RESULTS)} checks passed "
          f"in {elapsed:.2f} s")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
