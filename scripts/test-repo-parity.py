#!/usr/bin/env python3
# Paths: agents/** docs/** README.md AGENTS.md

import os
import re
import shlex
import subprocess
import sys
import tempfile
import time
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent

CHECK_TIMEOUT = 30


def git_tracked(root: Path) -> set:
    out = subprocess.run(
        ["git", "-C", str(root), "ls-files"],
        capture_output=True, text=True, timeout=CHECK_TIMEOUT, check=True,
    )
    return {line for line in out.stdout.split("\n") if line}


def read_text(path: Path) -> str:
    return path.read_text(encoding="utf-8", errors="replace")


def top_dirs(root: Path) -> set:
    proc = subprocess.run(
        ["git", "-C", str(root), "ls-files"],
        capture_output=True, text=True, check=False,
    )
    if proc.returncode == 0:
        names = {entry.split("/", 1)[0] for entry in proc.stdout.splitlines() if "/" in entry}
        return {n for n in names if not n.startswith(".")}
    return {p.name for p in root.iterdir()
            if p.is_dir() and not p.name.startswith(".")}


def frontmatter_name(path: Path) -> str | None:
    m = re.match(r"\A---\n(.*?)\n---", read_text(path), re.S)
    if not m:
        return None
    n = re.search(r"^name:\s*(.+?)\s*$", m.group(1), re.M)
    if not n:
        return None
    return n.group(1).strip().strip('"').strip("'")


REPO_SKILL_DIR_RE = re.compile(r"^agents/\.agents/skills/([^/]+)/SKILL\.md$")


def _repo_skill_dirs(tracked: set) -> list:
    return sorted(m.group(1) for t in tracked
                  if (m := REPO_SKILL_DIR_RE.match(t)))



def check_skills_store(root: Path, tracked: set):
    problems = []

    rel = "skills-lock.json"
    if rel in tracked:
        problems.append(f"FAIL {rel}: tracked again; the claude skills farm "
                        f"was removed with the claude package - vendor "
                        f"skills into agents/.agents/skills/ instead")
    elif (root / rel).exists():
        problems.append(f"FAIL {rel}: present on disk but not tracked; delete it")

    for t in sorted(tracked):
        if t.startswith("agents/.agents/skills/") and (root / t).is_symlink():
            problems.append(f"FAIL {t}: tracked symlink into "
                            f"{os.readlink(root / t)!r}; skills must be repo "
                            f"content - gitignore app-managed links")

    repo_skills = _repo_skill_dirs(tracked)
    if not repo_skills:
        problems.append("FAIL agents/.agents/skills/: no tracked repo-owned "
                        "skill dirs found")
    for name in repo_skills:
        fm_name = frontmatter_name(root / "agents" / ".agents" / "skills" / name / "SKILL.md")
        if fm_name != name:
            problems.append(f"FAIL agents/.agents/skills/{name}/SKILL.md: frontmatter "
                            f"name is {fm_name!r}; must equal the directory name")

    if problems:
        return False, problems
    return True, [
        f"{len(repo_skills)} tracked skill dirs keep name==dirname",
        "no skills-lock.json (claude-farm machinery removed with the "
        "claude package)",
    ]


NON_PACKAGE_DIRS = {
    "docs": "documentation tree, not a dotfile package",
    "evals": "eval harness and task fixtures, not a dotfile package",
    "go": "Go modules (the mission and quicknote CLIs), built by scripts/install-*, not a dotfile package",
    "ops": "ops tooling (terraform/packer/stt), not a dotfile package",
    "rataflow": "Rust crate built by install.sh (cargo install --path), not a dotfile package",
    "scripts": "repo scripts and test suites, not a dotfile package",
    "testdata": "test fixtures, not a dotfile package",
}

UPSTREAM_DOC_REFS = {
    "docs/pi-live-config.md": {
        "docs/cli.md": "upstream pi package's installed docs/, not this repo's docs/",
        "docs/configuration.md": "upstream pi package's installed docs/",
        "docs/settings.md": "upstream pi package's installed docs/",
    },
}

COUNT_CLAIM_RE = re.compile(r"(\d+)\s+(?:stow(?:ed)?|dotfile)\s+packages?\b", re.I)

DOC_STOW_MENTION_ALLOWLIST = {}
LINK_RE = re.compile(r"\]\(([^)\s]+)\)")
STOW_OPT_WITH_ARG = {"-d", "-t", "--dir", "--target"}
FRONTMATTER_SKIP = ("http://", "https://", "mailto:")


def scoped_docs(tracked: set) -> list:
    core = ["README.md", "AGENTS.md"]
    extra = sorted(
        t for t in tracked
        if re.match(r"docs/[^/]+\.md$", t)
    )
    return core + [d for d in extra]


def parse_stow_table(readme_text: str):
    lines = readme_text.split("\n")
    problems = []
    rows = []
    idx = None
    for i, line in enumerate(lines):
        if re.match(r"^##\s+Packages\s*$", line):
            idx = i
            break
    if idx is None:
        return [], ["FAIL README.md: no '## Packages' section found"]
    for line in lines[idx + 1:]:
        if not line.strip():
            continue
        if not line.startswith("|"):
            break
        cells = [c.strip() for c in line.strip().strip("|").split("|")]
        first = cells[0] if cells else ""
        if first.lower() == "package" or set(first) <= set(":- "):
            continue
        m = re.match(r"`([^`]+)`", first)
        if not m:
            problems.append(f"FAIL README.md: package table row {line!r} has "
                            f"no backticked package name in its first cell")
            continue
        rows.append(m.group(1))
    if not rows:
        problems.append("FAIL README.md: '## Packages' table has no rows")
    return rows, problems


def stow_command_packages(text: str):
    fenced = False
    for lineno, line in enumerate(text.split("\n"), start=1):
        stripped = line.strip()
        if stripped.startswith("```"):
            fenced = not fenced
            continue
        candidates = []
        if fenced and re.match(r"^stow\b", stripped):
            candidates.append((f"line {lineno}", stripped))
        for m in re.finditer(r"`(stow\b[^`\n]*)`", line):
            candidates.append((f"line {lineno}", m.group(1)))
        for ctx, cmd in candidates:
            try:
                tokens = shlex.split(cmd, comments=True)
            except ValueError:
                tokens = cmd.split("#")[0].split()
            skip_next = False
            for tok in tokens[1:]:
                if skip_next:
                    skip_next = False
                    continue
                if tok in STOW_OPT_WITH_ARG:
                    skip_next = True
                    continue
                if tok.startswith("-") or "$" in tok or "`" in tok:
                    continue
                if re.search(r"[<>*{}]", tok):
                    continue
                yield ctx, tok


def check_docs_accuracy(root: Path, tracked: set):
    problems = []
    docs = scoped_docs(tracked)
    missing_core = [d for d in ("README.md", "AGENTS.md") if d not in tracked]
    if missing_core:
        problems.append(f"FAIL {', '.join(missing_core)}: core doc not tracked")

    dirs = top_dirs(root)
    for pkg in sorted(NON_PACKAGE_DIRS):
        if pkg not in dirs:
            problems.append(f"FAIL NON_PACKAGE_DIRS: '{pkg}' is not a top-level "
                            f"dir anymore; remove the stale exemption")
        if pkg not in tracked and not any(t.startswith(pkg + "/") for t in tracked):
            problems.append(f"FAIL NON_PACKAGE_DIRS: '{pkg}' has no tracked files")

    table_rows, tbl_problems = parse_stow_table(read_text(root / "README.md"))
    problems.extend(tbl_problems)
    if table_rows:
        for pkg in table_rows:
            if pkg not in dirs:
                problems.append(f"FAIL README.md: package table lists '{pkg}', "
                                f"which is not a top-level dir")
            if pkg in NON_PACKAGE_DIRS:
                problems.append(f"FAIL README.md: package table lists '{pkg}', "
                                f"which is exempted as a non-package dir")
        stowable = dirs - set(NON_PACKAGE_DIRS)
        for pkg in sorted(stowable - set(table_rows)):
            problems.append(f"FAIL README.md: top-level dir '{pkg}' is missing "
                            f"from the Packages table")
        for pkg in sorted(set(table_rows) - stowable):
            if pkg in dirs:
                problems.append(f"FAIL README.md: '{pkg}' is in the table but "
                                f"exempted as non-package")

    exempt_used = set()
    stow_mention_used = set()
    for doc in docs:
        if doc not in tracked and doc in ("README.md", "AGENTS.md"):
            continue
        path = root / doc
        if not path.exists():
            problems.append(f"FAIL {doc}: tracked doc missing from the tree")
            continue
        text = read_text(path)

        for m in COUNT_CLAIM_RE.finditer(text):
            claimed = int(m.group(1))
            if table_rows and claimed != len(table_rows):
                problems.append(
                    f"FAIL {doc}: claims {claimed} dotfile packages; the README "
                    f"table lists {len(table_rows)} (the #11 drift class)")

        for ctx, pkg in stow_command_packages(text):
            if (doc, pkg) in DOC_STOW_MENTION_ALLOWLIST:
                stow_mention_used.add((doc, pkg))
                continue
            where = "an existing" if pkg in dirs else "a nonexistent"
            problems.append(f"FAIL {doc} ({ctx}): 'stow {pkg}' ({where} top-level "
                            f"dir): stow is gone; the profile's dotLinks place "
                            f"files (nix/lib/dot-link.nix, then `just switch`)")

        for m in re.finditer(r"`([^`\n]+)`", text):
            tok = m.group(1).strip()
            if "/" not in tok or " " in tok or "$" in tok:
                continue
            if tok.startswith(("-", "~", "/", "http")):
                continue
            if re.search(r"[<>*{}]", tok):
                continue
            head = tok.split("/", 1)[0]
            if head not in dirs:
                continue
            reason = UPSTREAM_DOC_REFS.get(doc, {}).get(tok)
            if reason:
                exempt_used.add((doc, tok))
                continue
            if not (root / tok).exists():
                problems.append(f"FAIL {doc}: references '{tok}', which does "
                                f"not exist in the repo")

        for m in LINK_RE.finditer(text):
            target = m.group(1).strip("<>").split("#")[0]
            if not target or target.startswith(FRONTMATTER_SKIP):
                continue
            if not ((root / doc).parent / target).exists() and not (root / target).exists():
                problems.append(f"FAIL {doc}: links to '{target}', which does "
                                f"not exist in the repo")

    for key in sorted(set(DOC_STOW_MENTION_ALLOWLIST) - stow_mention_used):
        problems.append(f"FAIL DOC_STOW_MENTION_ALLOWLIST: '{key[0]}' no longer "
                        f"runs 'stow {key[1]}'; remove the stale exemption: "
                        f"{DOC_STOW_MENTION_ALLOWLIST[key]}")
    for doc, refs in UPSTREAM_DOC_REFS.items():
        if doc not in tracked and doc not in docs:
            problems.append(f"FAIL UPSTREAM_DOC_REFS: exempted doc '{doc}' is "
                            f"not in the suite's scope; remove the stale exemption")
        for tok in refs:
            if (doc, tok) not in exempt_used:
                problems.append(f"FAIL UPSTREAM_DOC_REFS: '{doc}' no longer "
                                f"references '{tok}'; remove the stale exemption")

    if problems:
        return False, problems
    return True, [
        f"{len(docs)} tracked docs checked ({', '.join(docs[:4])}"
        f"{'...' if len(docs) > 4 else ''}): "
        f"package table rows == top-level dirs minus {len(NON_PACKAGE_DIRS)} "
        f"exempted non-package dirs ({len(table_rows)} rows)",
        "0 wrong package count claims, 0 `stow <pkg>` commands, "
        "0 dangling repo-anchored references or link targets "
        f"({len(exempt_used)} upstream-ref exemptions)",
    ]


def _build_skills_sandbox(base: Path, tracked: set) -> Path:
    root = base / "repo"
    root.mkdir(parents=True)
    for name in ("humanify", "nvim"):
        skill_dir = root / "agents" / ".agents" / "skills" / name
        skill_dir.mkdir(parents=True)
        (skill_dir / "SKILL.md").write_text(
            f"---\nname: {name}\ndescription: test skill\n---\nbody\n")
        tracked.add(f"agents/.agents/skills/{name}/SKILL.md")
    return root


def _negative_skills_cases():
    def name_mismatch(root, tracked):
        p = root / "agents" / ".agents" / "skills" / "humanify" / "SKILL.md"
        p.write_text(p.read_text().replace("name: humanify", "name: wrong-name"))

    def lock_returns(root, tracked):
        (root / "skills-lock.json").write_text("{}\n")
        tracked.add("skills-lock.json")

    def tracked_symlink(root, tracked):
        link = root / "agents" / ".agents" / "skills" / "app-linked"
        link.symlink_to("/opt/homebrew/Caskroom/app/0.0.0/skills/app-linked")
        tracked.add("agents/.agents/skills/app-linked")

    return [("skills: frontmatter name mismatch", name_mismatch,
             "frontmatter name is"),
            ("skills: tracked symlink in the store", tracked_symlink,
             "tracked symlink into"),
            ("skills: skills-lock.json returns", lock_returns,
             "tracked again")]


def _build_docs_sandbox(base: Path) -> tuple:
    root = base / "repo"
    root.mkdir(parents=True)
    readme = read_text(REPO / "README.md")
    (root / "README.md").write_text(readme)
    tracked = {"README.md", "AGENTS.md"}
    ag_refs = " ".join(f"`{tok}`" for tok in sorted(UPSTREAM_DOC_REFS.get("AGENTS.md", {})))
    (root / "AGENTS.md").write_text(f"# stub\n{ag_refs}\n")
    dirs = set(NON_PACKAGE_DIRS)
    rows, _ = parse_stow_table(readme)
    dirs |= set(rows)
    def materialize(tok: str) -> None:
        target = root / tok
        if tok.endswith("/"):
            target.mkdir(parents=True, exist_ok=True)
        else:
            target.parent.mkdir(parents=True, exist_ok=True)
            target.touch(exist_ok=True)

    for m in re.finditer(r"`([^`\n]+)`", readme):
        tok = m.group(1).strip()
        if "/" in tok and " " not in tok and "$" not in tok \
                and not tok.startswith(("-", "~", "/", "http")) \
                and not re.search(r"[<>*{}]", tok):
            head = tok.split("/", 1)[0]
            if head in dirs or head in NON_PACKAGE_DIRS:
                materialize(tok)
    for m in LINK_RE.finditer(readme):
        target = m.group(1).strip("<>").split("#")[0]
        if target and not target.startswith(FRONTMATTER_SKIP) and "/" in target \
                and not re.search(r"[<>*{}]", target):
            materialize(target)
    for d in dirs:
        (root / d).mkdir(exist_ok=True)
    for pkg in NON_PACKAGE_DIRS:
        (root / pkg / "tracked-file").touch()
        tracked.add(f"{pkg}/tracked-file")
    (root / "docs").mkdir(exist_ok=True)
    (root / "docs" / "pi-live-config.md").write_text(
        "Pi docs: see `docs/cli.md`, `docs/configuration.md`, "
        "`docs/settings.md` from the installed package.\n")
    tracked.add("docs/pi-live-config.md")
    for (doc, pkg) in DOC_STOW_MENTION_ALLOWLIST:
        p = root / doc
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(f"# stub\n\n```bash\nstow {pkg}\n```\n")
        tracked.add(doc)
    return root, tracked


def check_negative_sandbox(_root: Path, _tracked: set):
    failures = []

    def baseline_ok(check, root, tracked):
        ok, messages = check(root, tracked)
        if not ok:
            return ("unmutated sandbox already fails; the mutation proof is "
                    f"hollow: {'; '.join(messages)[:200]}")
        return None

    def run_and_expect(check, root, tracked, want):
        ok, messages = check(root, tracked)
        if ok:
            return f"did not fail (expected failure matching {want!r})"
        if not any(want in msg for msg in messages):
            return f"failed for the wrong reason; no message contains {want!r}: " \
                   f"{'; '.join(messages)[:200]}"
        return None

    with tempfile.TemporaryDirectory(prefix="repo-parity-neg-") as tmp:
        base = Path(tmp)
        for label, mutate, want in _negative_skills_cases():
            tracked = set()
            root = _build_skills_sandbox(
                base / label.replace(" ", "_").replace(":", ""), tracked)
            err = baseline_ok(check_skills_store, root, tracked)
            if err:
                failures.append(f"FAIL negative [{label}]: {err}")
                continue
            mutate(root, tracked)
            err = run_and_expect(check_skills_store, root, tracked, want)
            if err:
                failures.append(f"FAIL negative [{label}]: {err}")
        for label, mutate, want in _negative_docs_cases():
            root, tracked = _build_docs_sandbox(base / label.replace(" ", "_").replace(":", ""))
            err = baseline_ok(check_docs_accuracy, root, tracked)
            if err:
                failures.append(f"FAIL negative [{label}]: {err}")
                continue
            mutate(root)
            err = run_and_expect(check_docs_accuracy, root, tracked, want)
            if err:
                failures.append(f"FAIL negative [{label}]: {err}")

    if failures:
        return False, failures
    return True, ["all 7 sandbox mutations were caught by the matching check "
                  "(2 skills-store, 5 docs)"]


def _negative_docs_cases():
    def claim_bad_count(root):
        p = root / "README.md"
        rows, _ = parse_stow_table(p.read_text())
        p.write_text(p.read_text() +
                     f"\nThis repo ships {len(rows) + 1} stow packages.\n")

    def add_fake_table_row(root):
        p = root / "README.md"
        lines = p.read_text().split("\n")
        out = []
        inserted = False
        in_section = False
        for line in lines:
            out.append(line)
            if re.match(r"^##\s+Packages\s*$", line):
                in_section = True
            elif in_section and not inserted and line.strip().startswith("|") \
                    and set(line.strip()) <= set("|-: "):
                out.append("| `ghostpkg` | Ghost package that does not exist |")
                inserted = True
        p.write_text("\n".join(out))

    def add_fake_stow_command(root):
        p = root / "AGENTS.md"
        p.write_text(p.read_text() + "\n```\nstow ghostpkg\n```\n")

    def add_fake_path_ref(root):
        p = root / "AGENTS.md"
        p.write_text(p.read_text() + "\nRun `scripts/does-not-exist.py` first.\n")

    def add_dead_link(root):
        p = root / "README.md"
        p.write_text(p.read_text() + "\nSee [the missing doc](docs/missing-doc.md).\n")

    return [("docs: wrong stow count claim", claim_bad_count, "dotfile packages; the README"),
            ("docs: table row for missing dir", add_fake_table_row,
             "not a top-level dir"),
            ("docs: stow command for missing dir", add_fake_stow_command,
             "stow is gone"),
            ("docs: dangling path reference", add_fake_path_ref,
             "does not exist in the repo"),
            ("docs: dangling link target", add_dead_link,
             "which does not exist in the repo")]


ROOT_INSTRUCTION_BUDGETS = {"AGENTS.md": 2048}


def check_instruction_budget(root: Path, _tracked: set):
    problems, sizes = [], []
    for rel, budget in ROOT_INSTRUCTION_BUDGETS.items():
        size = len((root / rel).read_bytes())
        sizes.append(f"{rel} {size}/{budget} B")
        if size > budget:
            problems.append(f"FAIL {rel}: {size} bytes, over its {budget}-byte budget; "
                            f"move the new rule into a test, lint, or component doc")
    return (False, problems) if problems else (True, ["within budget: " + ", ".join(sizes)])


CHECKS = [
    ("P1 skills store parity", check_skills_store),
    ("P4 docs accuracy", check_docs_accuracy),
    ("P5 negative sandbox", check_negative_sandbox),
    ("P6 instruction budget", check_instruction_budget),
]


def main():
    start = time.monotonic()
    tracked = git_tracked(REPO)
    failures = []
    for name, fn in CHECKS:
        t0 = time.monotonic()
        try:
            result = fn(REPO, tracked)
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
    print(f"repo-parity suite: {len(CHECKS) - len(failures)}/{len(CHECKS)} "
          f"checks passed, {len(failures)} failed, {total:.2f}s total")
    if failures:
        print("FAILED checks: " + ", ".join(failures))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
