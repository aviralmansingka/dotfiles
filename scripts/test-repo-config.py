#!/usr/bin/env python3
# Paths: agents/.agents/skills/** pi/.pi/agent/settings.json gh-dash/** nvim/.markdownlint-cli2.yaml install.sh Brewfile dependencies.json nix/modules/** nix/lib/dot-link.nix **/pyproject.toml pi/.pi/agent/extensions/**
"""repo-config regression suite — CI surfaces X7, X8, X8b, X12, X13.

Offline and deterministic: no network, no $HOME mutation, no sleeps.
Each check prints PASS or FAIL with the file and the reason, and the
per-check and total run times. The script exits non-zero when any check
fails. See docs/ci-tests/repo-config.md for scope and known gaps.

YAML parsing uses the best parser available (no pip installs):
  1. PyYAML when importable;
  2. `ruby -ryaml` (ruby is preinstalled on GitHub ubuntu runners and is
     what the wired scripts/test-gh-dash-open-pr.sh already relies on);
  3. for SKILL.md frontmatter only, a vendored minimal parser that fails
     loudly on any syntax it does not model (including the unquoted-colon
     form that made the nvimr skill invisible, #203).
"""

import json
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent

# --------------------------------------------------------------------------
# YAML loading
# --------------------------------------------------------------------------

try:
    import yaml as _pyyaml  # noqa: N813
except ImportError:
    _pyyaml = None


def yaml_load_file(path: Path):
    """Parse a YAML file with a real parser (PyYAML or ruby)."""
    text = path.read_text()
    if _pyyaml is not None:
        return _pyyaml.safe_load(text)
    if shutil.which("ruby"):
        out = subprocess.run(
            ["ruby", "-ryaml", "-rjson", "-e",
             "print YAML.safe_load(File.read(ARGV.fetch(0))).to_json",
             str(path)],
            capture_output=True, text=True, timeout=30,
        )
        if out.returncode != 0:
            raise ValueError(out.stderr.strip() or "ruby YAML parse failed")
        return json.loads(out.stdout)
    raise RuntimeError(
        "no YAML parser available: install ruby (runners ship it) or PyYAML; "
        "this suite never pip-installs")


def frontmatter_load(text: str, path: Path):
    """Parse SKILL.md frontmatter. Falls back to the vendored minimal
    parser only when no real YAML parser exists."""
    if _pyyaml is not None:
        return _pyyaml.safe_load(text)
    if shutil.which("ruby"):
        with tempfile.NamedTemporaryFile("w", suffix=".yaml", delete=False) as tf:
            tf.write(text)
            tmp = tf.name
        try:
            out = subprocess.run(
                ["ruby", "-ryaml", "-rjson", "-e",
                 "print YAML.safe_load(File.read(ARGV.fetch(0))).to_json", tmp],
                capture_output=True, text=True, timeout=30,
            )
            if out.returncode != 0:
                raise ValueError(out.stderr.strip() or "ruby YAML parse failed")
            return json.loads(out.stdout)
        finally:
            Path(tmp).unlink(missing_ok=True)
    return frontmatter_minimal(text, path)


def frontmatter_minimal(text: str, path: Path):
    """Vendored YAML-subset parser for SKILL.md frontmatter.

    Models only `key: value`, double-quoted values, and the block scalars
    `>`, `>-`, `|`, `|-`. Any other construct raises, so an exotic
    frontmatter fails loudly instead of parsing to a wrong shape.
    """
    result = {}
    lines = text.split("\n")
    i = 0
    while i < len(lines):
        line = lines[i]
        if not line.strip() or line.lstrip().startswith("#"):
            i += 1
            continue
        m = re.match(r"^([A-Za-z0-9_-]+):\s*(.*)$", line)
        if not m:
            raise ValueError(f"unsupported frontmatter syntax: {line!r}")
        key, val = m.group(1), m.group(2).strip()
        if val in (">", ">-", "|", "|-"):
            block = []
            i += 1
            while i < len(lines) and (lines[i].startswith("  ") or lines[i] == ""):
                block.append(lines[i].strip())
                i += 1
            folded = " ".join(" ".join(block).split())
            result[key] = folded if ">" in val else "\n".join(block).strip()
            continue
        if val.startswith('"') and val.endswith('"') and len(val) >= 2:
            result[key] = val[1:-1]
        else:
            if val and val[0] in "[{&*!%@":
                raise ValueError(
                    f"unsupported frontmatter value for '{key}' "
                    f"(container/anchor syntax): {line!r}")
            if ": " in val:
                raise ValueError(
                    f"unquoted colon in value of '{key}' (the #203 class that "
                    f"hid the nvimr skill): {line!r}")
            if val == "":
                raise ValueError(f"empty value for '{key}'")
            result[key] = val
        i += 1
    return result


# --------------------------------------------------------------------------
# Helpers
# --------------------------------------------------------------------------

def git_files(*pathspecs):
    out = subprocess.run(
        ["git", "-C", str(REPO), "ls-files", "--", *pathspecs],
        capture_output=True, text=True, timeout=30, check=True,
    )
    return [line for line in out.stdout.split("\n") if line]


def brewfile_entries():
    brews, casks = set(), set()
    for line in (REPO / "Brewfile").read_text().splitlines():
        m = re.match(r'^\s*brew "([^"]+)"', line)
        if m:
            brews.add(m.group(1))
        m = re.match(r'^\s*cask "([^"]+)"', line)
        if m:
            casks.add(m.group(1))
    return brews, casks


# --------------------------------------------------------------------------
# X7 — SKILL.md frontmatter
# --------------------------------------------------------------------------

FRONTMATTER_RE = re.compile(r"\A---\n(.*?)\n---\n", re.S)


def check_skill_frontmatter():
    files = [f for f in git_files("agents/.agents/skills")
             if f.endswith("/SKILL.md")]
    if not files:
        return False, ["no tracked SKILL.md files found under agents/.agents/skills"]
    problems = []
    for rel in files:
        path = REPO / rel
        m = FRONTMATTER_RE.match(path.read_text())
        if not m:
            problems.append(f"FAIL {rel}: no '---' delimited frontmatter block")
            continue
        try:
            fm = frontmatter_load(m.group(1), path)
        except Exception as exc:  # noqa: BLE001
            problems.append(f"FAIL {rel}: frontmatter does not parse as YAML: {exc}")
            continue
        if not isinstance(fm, dict):
            problems.append(f"FAIL {rel}: frontmatter is not a mapping")
            continue
        for field in ("name", "description"):
            value = fm.get(field)
            if not isinstance(value, str) or not value.strip():
                problems.append(
                    f"FAIL {rel}: frontmatter '{field}' is missing or empty; "
                    f"the skill is invisible to agents (#203)")
    if problems:
        return False, problems
    return True, [f"all {len(files)} tracked SKILL.md frontmatters parse "
                  f"with non-empty name and description"]


# --------------------------------------------------------------------------
# X8 — dotfile packages <-> dotLink consistency
# --------------------------------------------------------------------------

# Top-level dirs that are dotfile-shaped (tracked root-level dot entries) but
# that no dotLink places under $HOME. This allowlist is the durable record of
# a known gap, not an endorsement. Remove an entry in the same change that
# adds its dotLink (or deletes the package). Since nix-common-core S05 every
# repository file reaches $HOME through dotLink (nix/lib/dot-link.nix), from a
# layer under nix/modules; install.sh places none.
DOTLINK_GAP_ALLOWLIST = {
    # zsh/ is the editable source Home Manager reads (programs.zsh reads
    # zsh/.zshenv and zsh/.zshrc and writes ~/.zshenv, ~/.zprofile and
    # ~/.zshrc), so no link may place those files (mission zsh-to-nix S01).
    "zsh",
}

# `dotLink "<target>" "<source>"` or `dotLinkWith { ... } "<target>" "<source>"`
# in a layer; the source is relative to the repository root.
DOTLINK_CALL = re.compile(
    r'\bdotLink(?:With\s+(?:\{[^}]*\}|\([^)]*\)))?\s+"([^"]+)"\s+"([^"]+)"', re.S)


def dotlink_calls():
    """Return [(file, target, source)] for every dotLink call under nix/modules."""
    calls = []
    for rel in git_files():
        if rel.startswith("nix/modules/") and rel.endswith(".nix") and (REPO / rel).is_file():
            for m in DOTLINK_CALL.finditer((REPO / rel).read_text()):
                calls.append((rel, m.group(1), m.group(2)))
    return calls


def dotfile_shaped_top_dirs():
    """Top-level dirs with at least one tracked root-level dot entry."""
    shaped = set()
    for f in git_files():
        parts = f.split("/")
        if len(parts) >= 2 and parts[1].startswith("."):
            shaped.add(parts[0])
    return shaped


def check_dotlinks():
    text = (REPO / "install.sh").read_text()
    problems = []

    calls = dotlink_calls()
    if not calls:
        return False, ["FAIL nix/modules: no dotLink call found"]
    tracked = set(git_files())
    linked = set()
    # Direction 1: every dotLink source is a tracked file or directory.
    for rel, target, source in calls:
        if source not in tracked and not any(f.startswith(source + "/") for f in tracked):
            problems.append(
                f"FAIL {rel}: dotLink \"{target}\" \"{source}\" names no tracked "
                f"file or directory (#197)")
        linked.add(source.split("/")[0])

    # Direction 2: every dotfile-shaped dir is linked or explicitly allowlisted.
    shaped = dotfile_shaped_top_dirs()
    for pkg in sorted(shaped - linked - set(DOTLINK_GAP_ALLOWLIST)):
        problems.append(
            f"FAIL {pkg}/: dotfile-shaped top-level dir that no dotLink under "
            f"nix/modules places and no allowlist entry in "
            f"scripts/test-repo-config.py (#197/#201). Add the dotLink, or "
            f"record the decision in DOTLINK_GAP_ALLOWLIST.")
    # Allowlist hygiene: entries must still be real, unlinked gaps.
    for pkg in sorted(set(DOTLINK_GAP_ALLOWLIST) - shaped):
        problems.append(
            f"FAIL DOTLINK_GAP_ALLOWLIST: '{pkg}' is not dotfile-shaped anymore; "
            f"remove the stale entry")
    for pkg in sorted(set(DOTLINK_GAP_ALLOWLIST) & linked):
        problems.append(
            f"FAIL DOTLINK_GAP_ALLOWLIST: '{pkg}' is now dotLinked; "
            f"remove the entry in the same change")

    # No stale rm -f of binaries nothing installs (#117 Atlas residue).
    for idx, line in enumerate(text.split("\n"), start=1):
        if re.search(r"rm\s+-\w*f", line) and (
                ".local/bin" in line or ".agents/skills" in line):
            problems.append(
                f"FAIL install.sh:{idx}: rm -f targets a binary or skill path "
                f"nothing installs anymore (#117 residue): {line.strip()}")

    # Optional steps stay command-guarded and idempotent (#199).
    for idx, line in enumerate(text.split("\n"), start=1):
        if "gh extension install" in line:
            if "cmd:gh" not in guard_for_line(text, idx):
                problems.append(f"FAIL install.sh:{idx}: gh extension install "
                                f"must stay behind a `command -v gh` guard (#199)")
            if "|| true" not in line:
                problems.append(f"FAIL install.sh:{idx}: gh extension install "
                                f"must keep `|| true` (idempotent, #199)")

    if problems:
        return False, problems
    return True, [
        f"{len(calls)} dotLink calls all name tracked sources",
        f"{len(shaped)} dotfile-shaped dirs are dotLinked or allowlisted "
        f"({len(DOTLINK_GAP_ALLOWLIST)} known-gap entries)",
        "no stale rm -f of uninstalled binaries; optional steps stay guarded",
    ]


def guard_for_line(text, target_lineno):
    """Active if-guards at a given 1-based line (flat if/fi blocks)."""
    guards = []
    for idx, line in enumerate(text.split("\n"), start=1):
        stripped = line.strip()
        if idx == target_lineno:
            return [label for label, on in guards if on]
        cmd_guard = re.match(r"^if\s+!?\s*command -v (\S+)", stripped)
        if cmd_guard:
            guards.append([f"cmd:{cmd_guard.group(1)}", True])
        elif re.match(r'^if\s*\[\[\s*"\$\(uname -s\)"\s*==\s*"Darwin"', stripped):
            guards.append(["darwin", True])
        elif stripped.startswith("if "):
            guards.append(["other", True])
        elif stripped == "else" or stripped.startswith("elif "):
            if guards:
                guards[-1][1] = False
        elif stripped == "fi":
            if guards:
                guards.pop()
    return []


# --------------------------------------------------------------------------
# X8b — gh-dash config consumer shape
# --------------------------------------------------------------------------

# Template fields gh-dash provides to keybinding commands (vendored from
# the gh-dash configuration docs).
GHDASH_TEMPLATE_FIELDS = {"RepoOwner", "RepoName", "PrNumber", "RepoPath"}


def check_ghdash_config():
    rel = "gh-dash/.config/gh-dash/config.yml"
    path = REPO / rel
    problems = []
    try:
        cfg = yaml_load_file(path)
    except Exception as exc:  # noqa: BLE001
        return False, [f"FAIL {rel}: does not parse as YAML: {exc}"]
    if not isinstance(cfg, dict):
        return False, [f"FAIL {rel}: top level is not a mapping"]

    bindings = cfg.get("keybindings")
    if not isinstance(bindings, dict) or not bindings:
        return False, [f"FAIL {rel}: keybindings section is missing or empty"]
    if "universal" in bindings:
        problems.append(
            f"FAIL {rel}: a universal-scope keybinding crashes gh-dash when "
            f"its command uses PrNumber (missingkey, #199); keep bindings in "
            f"the prs scope")
    if "prs" not in bindings:
        problems.append(f"FAIL {rel}: no prs-scope keybindings found")

    brews, _casks = brewfile_entries()
    shell_builtins = {"cd", "sh", "bash"}
    for scope, items in bindings.items():
        keys = [item.get("key") for item in items]
        if len(keys) != len(set(keys)):
            problems.append(f"FAIL {rel}: duplicate keys in '{scope}' scope")
        for item in items:
            key = item.get("key")
            if not isinstance(key, str) or not key.strip():
                problems.append(f"FAIL {rel}: binding with empty key in "
                                f"'{scope}' scope")
            for field in ("name", "command"):
                if not isinstance(item.get(field), str) or not item[field].strip():
                    problems.append(
                        f"FAIL {rel}: binding {key!r} has an empty {field}")
            command = item.get("command", "")
            for field in re.findall(r"\{\{\.(\w+)\}\}", command):
                if field not in GHDASH_TEMPLATE_FIELDS:
                    problems.append(
                        f"FAIL {rel}: binding {key!r} uses template field "
                        f"'{{{{.{field}}}}}' that gh-dash does not provide")
            # Every command word resolves: a brew pin or a repo helper.
            for segment in re.split(r"\|\||&&|\|", command):
                words = shlex.split(segment)
                if not words:
                    continue
                word = words[0]
                if word in shell_builtins:
                    continue
                helper = REPO / "gh-dash" / ".local" / "bin" / word
                script = REPO / "scripts" / word
                if helper.is_file() or script.is_file():
                    continue
                if word not in brews:
                    problems.append(
                        f"FAIL {rel}: binding {key!r} runs '{word}', which is "
                        f"neither a repo helper nor a Brewfile pin")

    # The tuicr review binding must stay in the prs scope on key C (#199).
    tuicr = [item for item in bindings.get("prs", [])
             if "tuicr" in item.get("command", "")]
    if len(tuicr) != 1:
        problems.append(f"FAIL {rel}: expected exactly one tuicr binding")
    elif tuicr[0].get("key") != "C":
        problems.append(
            f"FAIL {rel}: tuicr review binding moved off key 'C' "
            f"(now {tuicr[0].get('key')!r})")

    if problems:
        return False, problems
    return True, [
        "parses as YAML; keybindings live in the prs scope; keys are unique",
        "template fields exist; every command word is a repo helper or a "
        "Brewfile pin; the tuicr binding stays on key C",
    ]


# --------------------------------------------------------------------------
# X12 — markdownlint carries no line-length rule
# --------------------------------------------------------------------------

def check_markdownlint():
    rel_cfg = "nvim/.markdownlint-cli2.yaml"
    cfg_path = REPO / rel_cfg
    problems = []
    try:
        cfg = yaml_load_file(cfg_path)
    except Exception as exc:  # noqa: BLE001
        return False, [f"FAIL {rel_cfg}: does not parse as YAML: {exc}"]

    config = (cfg or {}).get("config") or {}
    if "AV001" in config:
        problems.append(
            f"FAIL {rel_cfg}: config.AV001 must be gone; the nvim wrap owns "
            f"line length and lint warns about none of it")
    if config.get("MD013") is not False:
        problems.append(
            f"FAIL {rel_cfg}: MD013 must stay disabled; nothing lints line "
            f"length")
    if (cfg or {}).get("customRules"):
        problems.append(
            f"FAIL {rel_cfg}: customRules must stay empty; the wrap rule is "
            f"removed")
    if (REPO / "nvim" / ".markdownlint-rules").exists():
        problems.append(
            "FAIL nvim/.markdownlint-rules: the unused AV001 rule dir must "
            "stay deleted")

    if problems:
        return False, problems
    return True, ["no line-length rule; MD013 disabled; no custom rule dir"]


# --------------------------------------------------------------------------
# X13 — config invariants (static, offline)
# --------------------------------------------------------------------------

GUARD_EXTENSIONS = ("extensions/python.ts",)
DEFERRED_RE = re.compile(r'exposure:\s*"deferred"')


def check_pi_settings():
    rel = "pi/.pi/agent/settings.json"
    path = REPO / rel
    try:
        settings = json.loads(path.read_text())
    except Exception as exc:  # noqa: BLE001
        return False, [f"FAIL {rel}: does not parse as JSON: {exc}"]
    problems = []
    indent = (settings.get("markdown") or {}).get("codeBlockIndent")
    if indent != "":
        problems.append(
            f"FAIL {rel}: markdown.codeBlockIndent is {indent!r}; it must be "
            f"\"\" so terminal-selected code blocks paste without the "
            f"2-space prefix (#166)")
    for entry in settings.get("extensions", []):
        if entry.startswith("+"):
            target = REPO / "pi" / ".pi" / "agent" / entry[1:]
            if not target.exists():
                problems.append(
                    f"FAIL {rel}: extension entry '{entry}' has no file at "
                    f"pi/.pi/agent/{entry[1:]}")
    # Guards that replace prompt prose (python.ts blocks bash-wrapped inline
    # Python): the rule is enforced only while its extension stays enabled.
    for guard in GUARD_EXTENSIONS:
        if f"+{guard}" not in settings.get("extensions", []):
            problems.append(f"FAIL {rel}: '+{guard}' is not enabled; its tool_call "
                            f"guard enforces a rule no prompt states any more")
    deferred = sorted(
        t for t in git_files("pi/.pi/agent/extensions/**.ts")
        if DEFERRED_RE.search((REPO / t).read_text()))
    if deferred and "+tool_search" not in settings.get("defaultTools", []):
        problems.append(f"FAIL {rel}: defaultTools lacks '+tool_search', so the "
                        f"deferred tools in {', '.join(deferred)} are unreachable")
    if problems:
        return False, problems
    return True, ["valid JSON; markdown.codeBlockIndent is the empty string; "
                  "every +extensions entry exists on disk; guard extensions "
                  f"enabled; tool_search reaches {len(deferred)} deferred-tool file(s)"]


def check_brewfile_deps():
    rel = "dependencies.json"
    try:
        deps = json.loads((REPO / rel).read_text())
    except Exception as exc:  # noqa: BLE001
        return False, [f"FAIL {rel}: does not parse as JSON: {exc}"]
    brews, casks = brewfile_entries()
    if not brews:
        return False, ["FAIL Brewfile: no `brew \"name\"` lines found"]
    macos_map = (deps.get("package_mappings") or {}).get("macos") or {}
    problems = []
    for category, block in (deps.get("categories") or {}).items():
        for pkg in block.get("packages", []):
            mapped = macos_map.get(pkg, pkg)
            if pkg not in brews and mapped is not None and mapped not in brews:
                problems.append(
                    f"FAIL {rel}: pinned package '{pkg}' (category "
                    f"'{category}') is missing from the Brewfile; a "
                    f"regeneration once silently dropped Bun (#212)")
    for group, names in (deps.get("casks") or {}).items():
        for cask in names:
            if cask not in casks:
                problems.append(
                    f"FAIL {rel}: pinned cask '{cask}' (group '{group}') is "
                    f"missing from the Brewfile")
    if problems:
        return False, problems
    return True, ["every pinned package and cask in dependencies.json is "
                  "installed by the Brewfile (macOS-null mappings excused)"]


# --------------------------------------------------------------------------
# Runner
# --------------------------------------------------------------------------

def check_python_packaging():
    """X14: every Python project builds with uv_build; Hatch never returns."""
    import tomllib
    problems = []
    projects = git_files("*pyproject.toml")
    for rel in projects:
        try:
            data = tomllib.loads((REPO / rel).read_text())
        except Exception as exc:  # noqa: BLE001
            problems.append(f"FAIL {rel}: does not parse as TOML: {exc}")
            continue
        build = data.get("build-system") or {}
        if build.get("build-backend") != "uv_build":
            problems.append(f"FAIL {rel}: build-backend is {build.get('build-backend')!r}; "
                            f"use \"uv_build\" (uv for every Python project)")
        if not any(str(r).startswith("uv_build") for r in build.get("requires", [])):
            problems.append(f"FAIL {rel}: build-system requires does not list uv_build")
        if "hatch" in (data.get("tool") or {}):
            problems.append(f"FAIL {rel}: [tool.hatch] is configured; Hatch is not used here")
    if problems:
        return False, problems
    return True, [f"{len(projects)} pyproject.toml file(s) build with uv_build, no Hatch"]


CHECKS = [
    ("X7 skill-frontmatter", check_skill_frontmatter),
    ("X8 dotlink-coverage", check_dotlinks),
    ("X8b gh-dash-config", check_ghdash_config),
    ("X12 markdownlint-config", check_markdownlint),
    ("X13 pi-settings", check_pi_settings),
    ("X13 brewfile-deps", check_brewfile_deps),
    ("X14 python-packaging", check_python_packaging),
]


def main():
    start = time.monotonic()
    failures = []
    for name, fn in CHECKS:
        t0 = time.monotonic()
        try:
            result = fn()
        except Exception as exc:  # noqa: BLE001
            result = (False, [f"FAIL {name}: check crashed: {exc!r}"])
        elapsed = time.monotonic() - t0
        status, messages = result
        label = "PASS" if status is True else ("SKIP" if status == "SKIP" else "FAIL")
        for message in messages:
            print(f"{label} {name} ({elapsed:.2f}s): {message}")
        if status is False:
            failures.append(name)
    total = time.monotonic() - start
    print(f"repo-config suite: {len(CHECKS) - len(failures)}/{len(CHECKS)} "
          f"checks passed, {len(failures)} failed, {total:.2f}s total")
    if failures:
        print("FAILED checks: " + ", ".join(failures))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
