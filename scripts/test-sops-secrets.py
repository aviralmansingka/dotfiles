#!/usr/bin/env python3
# Paths: secrets/** .sops.yaml nix/** scripts/sops-check.py scripts/test-sops-secrets.py scripts/bao-rotate.py
"""sops-secrets suite — the fleet's encrypted files and the names the Nix
modules read out of them agree, offline and without a key.

What it locks, in the order it runs:

  1. `secrets/` holds only sops-encrypted YAML. A plaintext file seeded there
     (an `.env`, a backup, a hand-decrypted copy) fails. The two names the root
     `.gitignore` reserves for local scratch (`keys.txt`, `*.dec.*`) are out of
     scope: they cannot be committed.
  2. Every `secrets/*.yaml` parses and carries a `sops:` metadata block with a
     version. A YAML file without one is plaintext that got tracked.
  3. `scripts/sops-check.py` (the `just secrets-check` guard) passes on the
     tree: one creation rule per file, every rule's recipients wrapped in the
     file, the admin recipient on every rule, no plaintext value.
  4. Every `sops.secrets.<name>` a Nix module declares has a matching
     top-level key in the secrets file that module references through
     `sops.defaultSopsFile` (its own, or one it reaches through `imports`; for
     a layer under nix/modules/<layer>, the file of every host nix/lib/fleet.nix
     stacks that layer on).
     This is the gap the build catches only on a Linux host:
     `sops-install-secrets -check-mode=sopsfile` refuses a declared key that is
     absent, so a Mac-only edit looks fine until the deploy.
  5. One access file per host (mission openbao-secret-delivery, S02): every
     `secrets/*.yaml` is a known host file and holds only the keys
     `HOST_FILES` allows it. devbox and macbook hold exactly
     `openbao-approle.json` and may be absent until the owner creates them;
     homelab holds that, the OpenBao exception (`openbao-init.json`,
     `openbao-snapshot-token`) and the keys pending owner deletion
     (`HOMELAB_PENDING_OWNER_DELETION`). Fleet hosts get no sops file. The host
     list in nix/services/openbao.nix must name the same workstations. Key
     names are plaintext in sops YAML, so no key is needed.

     A pending key is allowed only while nothing in nix/ still consumes it
     (S04, decision C02). A consumer is any non-comment line of any file under
     nix/ that names its deployed path, `sops-nix/secrets/<key>` (the shape of
     `%h/.config/...`, `$HOME/.config/...` and `~/.config/...` alike), or reads
     `config.sops.secrets."<key>".path` (quoted or bare). A bare declaration,
     `sops.secrets."<key>"...` without `.path`, is not a consumer: sops-nix
     needs it for as long as the key exists, so it goes with the owner's
     `sops unset`. Once the list is empty, homelab holds exactly
     {openbao-approle.json, openbao-init.json, openbao-snapshot-token}.

Offline, deterministic, key-free, sub-second: no network, no sops, no Nix, no
$HOME mutation, no sleeps. YAML comes from PyYAML when it is importable and
from `ruby -ryaml` otherwise (the pattern scripts/sops-check.py uses), so the
suite runs on the CI runner and on a bare macOS python3 alike. A missing YAML
parser SKIPs the parse-dependent checks locally and FAILs under `STRICT=1`,
the repo's dual-mode rule. See docs/secrets.md for the runbooks.

    python3 scripts/test-sops-secrets.py              # the real tree
    python3 scripts/test-sops-secrets.py --selftest   # seeded failures, tmp copy
"""

from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SECRETS_DIR = ROOT / "secrets"
NIX_DIR = ROOT / "nix"
SOPS_CHECK = ROOT / "scripts" / "sops-check.py"
CHECK_TIMEOUT = 30  # per subprocess call, seconds
STRICT = os.environ.get("STRICT") == "1"

# Names the root .gitignore reserves for local scratch under secrets/. They can
# never be committed, so they are not this suite's business.
SCRATCH_NAMES = ("keys.txt",)
SCRATCH_MARKERS = (".dec.",)

DEFAULT_SOPS_FILE = re.compile(r"sops\.defaultSopsFile\s*=\s*([^;]+);")
SECRETS_BLOCK = re.compile(r"sops\.secrets\s*=\s*\{")
SECRETS_SINGLE = re.compile(r'sops\.secrets\.([A-Za-z0-9_.-]+)\s*\.\s*\w+\s*=')
QUOTED_KEY = re.compile(r'"([A-Za-z0-9_.-]+)"\s*\.')
RELATIVE_IMPORT = re.compile(r"(?:\.{1,2}/[\w./+-]+)")

RESULTS = []

# --------------------------------------------------------------------------
# Check 5 data: the allowed key set per secrets file (S02, "one access file
# per host"). Key names are plaintext in sops YAML, so this is offline.
# --------------------------------------------------------------------------

APPROLE_KEY = "openbao-approle.json"

# The approved exception: OpenBao's own custody material stays in the lab's
# file (unseal shares + root token, and the snapshot-only token).
HOMELAB_OPENBAO_KEYS = frozenset({"openbao-init.json", "openbao-snapshot-token"})

# homelab's keys whose consumers S04 moved to OpenBao. Each stays allowed in
# secrets/homelab.yaml only while no Nix module consumes it (check 5), so the
# owner can verify each consumer live before `sops unset`. The owner's final
# change deletes the keys and this list;
# with the list empty the file must hold exactly the three OpenBao keys.
HOMELAB_PENDING_OWNER_DELETION = frozenset({
    "pi-stt-worker.env",
    "pi-telegram.env",
    "pi-whatsapp.env",
    "pi-mcp-oauth.env",
    "pi-opengateway.env",
    "fleet-provision-postgres.env",
    "fleet-provision-temporal.env",
})

# name -> (required keys, allowed keys, may the file be absent?)
# `required` must all be present; nothing outside `allowed` may be. devbox and
# macbook are pending the owner (their age recipients are not in the repo), so
# an absent file passes, and the rule applies the moment the file exists.
# homelab's openbao-approle.json is likewise owner-pending, so it is allowed
# but not yet required.
HOST_FILES = {
    # openbao-approle.json becomes required with the last pending deletion: the
    # end state is exactly the three OpenBao keys.
    "homelab": (HOMELAB_OPENBAO_KEYS | (frozenset() if HOMELAB_PENDING_OWNER_DELETION
                                        else frozenset({APPROLE_KEY})),
                {APPROLE_KEY} | HOMELAB_OPENBAO_KEYS | HOMELAB_PENDING_OWNER_DELETION,
                False),
    "devbox": (frozenset({APPROLE_KEY}), frozenset({APPROLE_KEY}), True),
    "macbook": (frozenset({APPROLE_KEY}), frozenset({APPROLE_KEY}), True),
}

# The workstations that get an AppRole: every HOST_FILES entry. Must equal
# the `hosts` list in nix/services/openbao.nix.
OPENBAO_NIX = NIX_DIR / "services" / "openbao.nix"
HOSTS_LIST = re.compile(r"^\s*hosts\s*=\s*\[([^\]]*)\];", re.MULTILINE)


def record(name, ok, reason="", secs=None):
    RESULTS.append((name, ok, reason))
    label = "PASS" if ok is True else "FAIL" if ok is False else "SKIP"
    timing = " (%.2f s)" % secs if secs is not None else ""
    suffix = " — %s" % reason if reason else ""
    print("%s %s%s%s" % (label, name, suffix, timing))


# --------------------------------------------------------------------------
# YAML: PyYAML, else ruby. Never pip-installs, never touches the network.
# --------------------------------------------------------------------------

try:
    import yaml as _pyyaml  # noqa: N813
except ImportError:  # pragma: no cover - depends on the interpreter image
    _pyyaml = None


def yaml_parser():
    """Return a callable `text -> object`, or None when no parser exists."""
    if _pyyaml is not None:
        return lambda text: _pyyaml.safe_load(text)
    if shutil.which("ruby"):
        def via_ruby(text):
            out = subprocess.run(
                ["ruby", "-ryaml", "-rjson", "-e",
                 "print YAML.safe_load(STDIN.read).to_json"],
                input=text, capture_output=True, text=True,
                timeout=CHECK_TIMEOUT,
            )
            if out.returncode != 0:
                raise ValueError(out.stderr.strip() or "ruby YAML parse failed")
            return json.loads(out.stdout)

        return via_ruby
    return None


# --------------------------------------------------------------------------
# Check 1 — only encrypted YAML lives under secrets/
# --------------------------------------------------------------------------


def secrets_entries():
    """Every non-scratch file under secrets/, recursively."""
    entries = []
    if not SECRETS_DIR.is_dir():
        return entries
    for path in sorted(SECRETS_DIR.rglob("*")):
        if not path.is_file():
            continue
        if path.name in SCRATCH_NAMES:
            continue
        if any(marker in path.name for marker in SCRATCH_MARKERS):
            continue
        entries.append(path)
    return entries


def check_secrets_tree_shape():
    if not SECRETS_DIR.is_dir():
        return False, "secrets/ is missing"
    stray = [
        p.relative_to(ROOT).as_posix()
        for p in secrets_entries()
        if p.suffix not in (".yaml", ".yml")
    ]
    if stray:
        return False, (
            "%s: plaintext file in secrets/ (only sops-encrypted *.yaml may "
            "live here)" % ", ".join(stray)
        )
    return True, "%d file(s), all *.yaml" % len(secrets_entries())


# --------------------------------------------------------------------------
# Check 2 — every secrets YAML has a sops metadata block
# --------------------------------------------------------------------------


def check_sops_blocks(load_yaml):
    files = [p for p in secrets_entries() if p.suffix in (".yaml", ".yml")]
    if not files:
        return False, "no secrets file to check"
    problems = []
    for path in files:
        rel = path.relative_to(ROOT).as_posix()
        try:
            doc = load_yaml(path.read_text())
        except Exception as exc:  # noqa: BLE001 - any parse error is a failure
            problems.append("%s: does not parse: %s" % (rel, exc))
            continue
        if not isinstance(doc, dict):
            problems.append("%s: no sops block, so this file is not encrypted" % rel)
            continue
        block = doc.get("sops")
        if not isinstance(block, dict):
            problems.append("%s: no sops block, so this file is not encrypted" % rel)
            continue
        if not block.get("version"):
            problems.append("%s: sops block has no version" % rel)
    if problems:
        return False, "; ".join(problems)
    return True, "%d file(s) carry a sops block" % len(files)


# --------------------------------------------------------------------------
# Check 3 — the guard itself (just secrets-check) is green
# --------------------------------------------------------------------------


def check_guard_script():
    if not SOPS_CHECK.is_file():
        return None, "scripts/sops-check.py is missing", None
    started = time.time()
    out = subprocess.run(
        [sys.executable, str(SOPS_CHECK)],
        cwd=str(ROOT), capture_output=True, text=True,
        timeout=CHECK_TIMEOUT, stdin=subprocess.DEVNULL,
    )
    secs = time.time() - started
    if out.returncode != 0:
        detail = (out.stdout + out.stderr).strip().splitlines()
        return False, "scripts/sops-check.py exited %d: %s" % (
            out.returncode, "; ".join(detail[-3:])
        ), secs
    tail = out.stdout.strip().splitlines()
    return True, tail[0] if tail else "exit 0", secs


# --------------------------------------------------------------------------
# Check 4 — every sops.secrets name exists in the file its module references
# --------------------------------------------------------------------------


CLOSERS = {"{": "}", "[": "]"}


def bracket_at(text, index):
    """The balanced `{ ... }` / `[ ... ]` slice starting at `index`, quotes respected."""
    start = index
    opener = text[index]
    closer = CLOSERS[opener]
    depth = 0
    while index < len(text):
        char = text[index]
        if char == '"':
            index += 1
            while index < len(text) and text[index] != '"':
                index += 2 if text[index] == "\\" else 1
        elif char == opener:
            depth += 1
        elif char == closer:
            depth -= 1
            if depth == 0:
                return text[start:index + 1]
        index += 1
    return None


def declared_secrets(text):
    """(names, unsupported) from a module's text."""
    names = set()
    unsupported = []
    match = SECRETS_BLOCK.search(text)
    if match:
        block = bracket_at(text, match.end() - 1)
        if block is None:
            return names, ["sops.secrets = { that never closes"]
        names.update(QUOTED_KEY.findall(block))
        if re.search(r"\bsopsFile\b", block):
            unsupported.append(
                "sops.secrets declares a per-secret `sopsFile`; this guard "
                "reads only `sops.defaultSopsFile`"
            )
    names.update(SECRETS_SINGLE.findall(text))
    return {n for n in names if n and n != "sops"}, unsupported


def modules_with_secrets():
    """[(module path, names, unsupported)] for every Nix file declaring secrets."""
    found = []
    if not NIX_DIR.is_dir():
        return found
    for path in sorted(NIX_DIR.rglob("*.nix")):
        names, unsupported = declared_secrets(path.read_text())
        if names or unsupported:
            found.append((path, names, unsupported))
    return found


def imports_of(text):
    """Relative nix paths a module pulls in (`imports = [ ... ]`, `import x`)."""
    tokens = []
    for match in re.finditer(r"\bimports\s*=\s*\[", text):
        block = bracket_at(text, match.end() - 1)
        if block is not None:
            tokens.extend(RELATIVE_IMPORT.findall(block))
    tokens.extend(
        m.group(1) for m in re.finditer(r"\bimport\s+(\.{1,2}/[\w./+-]+)", text)
    )
    return tokens


def resolve_import(parent, token):
    target = (parent / token).resolve()
    if target.is_dir():
        target = target / "default.nix"
    return target


def referenced_sops_files(module):
    """[(secrets file, the module that names it)] reachable from `module`."""
    seen = set()
    queue = [module.resolve()]
    found = []
    while queue:
        current = queue.pop(0)
        if current in seen or not current.is_file():
            continue
        seen.add(current)
        text = current.read_text()
        match = DEFAULT_SOPS_FILE.search(text)
        if match:
            raw = match.group(1).strip().strip('"').strip()
            found.append(((current.parent / raw).resolve(), current))
            continue
        for token in imports_of(text):
            queue.append(resolve_import(current.parent, token))
    return found


# One Linux host in nix/lib/fleet.nix: `<host> = { layers = [ ... ]; module = <expr>; };`
HOST_ENTRY = re.compile(
    r"(\w[\w-]*)\s*=\s*\{\s*layers\s*=\s*\[([^\]]*)\];\s*module\s*=\s*([^;]+);"
)


def stacking_hosts(module, root=None):
    """[host module] for every host nix/lib/fleet.nix stacks `module`'s layer on.

    A layer (nix/modules/<layer>/default.nix) declares secrets but never names a
    secrets file: the host file does, and the constructor stacks the two. So the
    file a layer's secrets live in is the one each stacking host names.
    """
    root = root or ROOT
    fleet = root / "nix" / "lib" / "fleet.nix"
    module = module.resolve()
    if not fleet.is_file() or module.name != "default.nix":
        return []
    layer_dir = module.parent
    if layer_dir.parent != (root / "nix" / "modules").resolve():
        return []
    hosts = []
    for _name, layers, expr in HOST_ENTRY.findall(fleet.read_text()):
        if layer_dir.name not in re.findall(r'"([^"]+)"', layers):
            continue
        expr = expr.strip()
        concat = re.fullmatch(r'modules\s*\+\s*"/?([^"]+)"', expr)
        if concat:
            hosts.append((root / "nix" / "modules" / concat.group(1)).resolve())
        elif RELATIVE_IMPORT.fullmatch(expr):
            hosts.append((fleet.parent / expr).resolve())
    return hosts


def rel(path):
    """Repo-relative posix path when it is inside the tree, else the path."""
    try:
        return path.relative_to(ROOT).as_posix()
    except ValueError:
        return str(path)


def check_declared_names(load_yaml):
    declarations = modules_with_secrets()
    if not declarations:
        return False, "no module declares sops.secrets; the guard checks nothing"
    problems = []
    checked = 0
    for module, names, unsupported in declarations:
        rel_path = rel(module)
        problems.extend("%s: %s" % (rel_path, reason) for reason in unsupported)
        if not names:
            continue
        files = referenced_sops_files(module)
        if not files:
            # A layer: its secrets live in each stacking host's file.
            for host in stacking_hosts(module):
                files.extend(referenced_sops_files(host))
        if not files:
            problems.append(
                "%s: declares sops.secrets but no sops.defaultSopsFile is "
                "reachable from it" % rel_path
            )
            continue
        for path, owner in files:
            if not path.is_file():
                problems.append(
                    "%s: sops.defaultSopsFile points at %s, which does not exist"
                    % (rel(owner), rel(path))
                )
        readable = []
        for path, _owner in files:
            if not path.is_file():
                continue
            try:
                doc = load_yaml(path.read_text())
            except Exception as exc:  # noqa: BLE001
                problems.append("%s: does not parse: %s" % (rel(path), exc))
                continue
            if isinstance(doc, dict):
                readable.append((path, doc))
        known = set()
        for _path, doc in readable:
            known.update(k for k in doc if isinstance(k, str))
        known.discard("sops")
        where = ", ".join(rel(p) for p, _d in readable)
        for name in sorted(names):
            checked += 1
            if name not in known:
                problems.append(
                    '%s: sops.secrets."%s" has no key in %s'
                    % (rel_path, name, where or "the referenced secrets file")
                )
    if problems:
        return False, "; ".join(problems)
    return True, "%d declared name(s) found in their secrets file" % checked


# --------------------------------------------------------------------------
# Check 5 — one access file per host, and only the keys it is allowed
# --------------------------------------------------------------------------


def openbao_hosts():
    """The `hosts` list in nix/services/openbao.nix, or None when absent."""
    if not OPENBAO_NIX.is_file():
        return None
    match = HOSTS_LIST.search(OPENBAO_NIX.read_text())
    if not match:
        return None
    return set(re.findall(r'"([^"]+)"', match.group(1)))


def consumers_of(keys):
    """{key: ["nix/<file>:<line>", ...]} for each key a nix/ file still consumes.

    A consumer is a non-comment line naming `sops-nix/secrets/<key>` or reading
    `config.sops.secrets."<key>".path` / `config.sops.secrets.<key>.path`. A bare
    `sops.secrets."<key>"` declaration is not one.
    """
    patterns = {
        key: re.compile(
            r"sops-nix/secrets/%s(?![A-Za-z0-9_.-])"
            r"|sops\.secrets\.(?:\"%s\"|%s)\s*\.\s*path\b"
            % (re.escape(key), re.escape(key), re.escape(key))
        )
        for key in keys
    }
    found = {}
    for path in sorted(NIX_DIR.rglob("*")):
        if not path.is_file():
            continue
        try:
            lines = path.read_text().splitlines()
        except (UnicodeDecodeError, OSError):
            continue
        for number, line in enumerate(lines, start=1):
            if line.lstrip().startswith("#"):
                continue
            for key, pattern in patterns.items():
                if pattern.search(line):
                    found.setdefault(key, []).append("%s:%d" % (rel(path), number))
    return found


def check_host_key_sets(load_yaml):
    problems = []
    notes = []
    present = {}
    for path in secrets_entries():
        if path.suffix not in (".yaml", ".yml"):
            continue  # check 1 owns stray files
        name = path.relative_to(SECRETS_DIR).as_posix().rsplit(".", 1)[0]
        if name not in HOST_FILES:
            problems.append(
                "%s: not a known host file (%s); fleet hosts keep the credential "
                "the provisioner delivers and get no sops file"
                % (rel(path), ", ".join(sorted(HOST_FILES)))
            )
            continue
        present[name] = path

    for name, (required, allowed, may_be_absent) in sorted(HOST_FILES.items()):
        path = present.get(name)
        if path is None:
            if may_be_absent:
                notes.append("%s pending owner" % name)
            else:
                problems.append("secrets/%s.yaml: missing" % name)
            continue
        try:
            doc = load_yaml(path.read_text())
        except Exception as exc:  # noqa: BLE001
            problems.append("%s: does not parse: %s" % (rel(path), exc))
            continue
        if not isinstance(doc, dict):
            continue  # check 2 reports it
        keys = {k for k in doc if isinstance(k, str)} - {"sops"}
        extra = sorted(keys - set(allowed))
        missing = sorted(set(required) - keys)
        if extra:
            problems.append("%s: key(s) not allowed: %s" % (rel(path), ", ".join(extra)))
        if missing:
            problems.append("%s: missing required key(s): %s" % (rel(path), ", ".join(missing)))
        if name == "homelab" and APPROLE_KEY not in keys and APPROLE_KEY not in required:
            notes.append("homelab %s pending owner" % APPROLE_KEY)
        if name == "homelab":
            pending = sorted(keys & HOMELAB_PENDING_OWNER_DELETION)
            consumed = consumers_of(pending)
            for key in pending:
                if key in consumed:
                    problems.append(
                        "%s: %s is pending owner deletion but still consumed by %s; "
                        "read it from OpenBao (bao-exec) or take it off the list"
                        % (rel(path), key, ", ".join(consumed[key]))
                    )
            if pending:
                notes.append("%d key(s) pending owner deletion, none consumed" % len(pending))

    declared = openbao_hosts()
    want = set(HOST_FILES)
    if declared is None:
        problems.append("%s: no `hosts = [ ... ];` list" % rel(OPENBAO_NIX))
    elif declared != want:
        problems.append(
            "%s: hosts list %s does not match the host files %s"
            % (rel(OPENBAO_NIX), sorted(declared), sorted(want))
        )

    if problems:
        return False, "; ".join(problems)
    summary = "%d host file(s) within their key sets" % len(present)
    if notes:
        summary += " (%s)" % "; ".join(notes)
    return True, summary


# --------------------------------------------------------------------------
# The selftest: seeded failures in a throwaway copy
# --------------------------------------------------------------------------

COPY_PATHS = (".sops.yaml", "secrets", "nix", "scripts/sops-check.py",
              "scripts/test-sops-secrets.py")


def make_copy(base):
    """A minimal tree the suite can run against: config, secrets, modules."""
    root = Path(base) / "repo"
    (root / "scripts").mkdir(parents=True)
    for relative in COPY_PATHS:
        source = ROOT / relative
        target = root / relative
        if source.is_dir():
            shutil.copytree(source, target,
                            ignore=shutil.ignore_patterns("keys.txt", "*.dec.*"))
        else:
            if target.parent == root / "scripts":
                target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, target)
    return root


def run_suite(root):
    out = subprocess.run(
        [sys.executable, str(root / "scripts" / "test-sops-secrets.py")],
        cwd=str(root), capture_output=True, text=True,
        timeout=CHECK_TIMEOUT, stdin=subprocess.DEVNULL,
        env={k: v for k, v in os.environ.items() if k != "STRICT"},
    )
    return out.returncode, out.stdout + out.stderr


def selftest():
    cases = []

    def grow(name, mutate, want):
        cases.append((name, mutate, want))

    grow("clean copy passes", lambda root: None, None)

    def seed_plaintext_yaml(root):
        (root / "secrets" / "plain.yaml").write_text("api_key: hunter2\n")

    grow("secrets YAML without a sops block", seed_plaintext_yaml, "no sops block")

    def seed_plaintext_env(root):
        (root / "secrets" / "pi-slack-mcp.env").write_text("SLACK_TOKEN=xoxb-123\n")

    grow("plaintext file seeded under secrets/", seed_plaintext_env,
         "plaintext file in secrets/")

    def seed_missing_key(root):
        module = root / "nix" / "modules" / "control-plane" / "default.nix"
        text = module.read_text()
        text = text.replace(
            '        "openbao-init.json".mode = "0400";',
            '        "openbao-init.json".mode = "0400";\n'
            '        "pi-slack-mcp.env".mode = "0400";',
        )
        module.write_text(text)

    grow("sops.secrets name with no key in its file", seed_missing_key,
         'sops.secrets."pi-slack-mcp.env" has no key')

    # --- check 5 fixtures. A host file is a few `ENC[...]` leaves over the
    # homelab file's own sops block (ciphertext only; no MAC is checked
    # offline), plus a creation rule for it carrying the admin recipient, so
    # `scripts/sops-check.py` sees a well-formed pair and only check 5 decides.

    def add_host_file(root, name, keys):
        homelab = (root / "secrets" / "homelab.yaml").read_text()
        block = homelab[homelab.index("\nsops:") + 1:]
        body = "".join(
            "%s: ENC[AES256_GCM,data:AAAA,iv:AAAA,tag:AAAA,type:str]\n" % key
            for key in keys
        )
        (root / "secrets" / ("%s.yaml" % name)).write_text(body + block)
        config = root / ".sops.yaml"
        text = config.read_text()
        admin = re.search(r"\b(age1[0-9a-z]{20,})", text.split("secrets/homelab", 1)[1]).group(1)
        config.write_text(
            text.rstrip("\n")
            + "\n\n  - path_regex: (^|/)secrets/%s\\.yaml$\n    age: >-\n      %s\n"
            % (name, admin)
        )

    def add_homelab_key(root, key):
        path = root / "secrets" / "homelab.yaml"
        text = path.read_text()
        cut = text.index("\nsops:") + 1
        path.write_text(
            text[:cut]
            + "%s: ENC[AES256_GCM,data:AAAA,iv:AAAA,tag:AAAA,type:str]\n" % key
            + text[cut:]
        )

    grow("macbook.yaml with exactly openbao-approle.json passes",
         lambda root: add_host_file(root, "macbook", [APPROLE_KEY]), None)
    grow("devbox.yaml with an extra key fails",
         lambda root: add_host_file(root, "devbox", [APPROLE_KEY, "pi-telegram.env"]),
         "secrets/devbox.yaml: key(s) not allowed: pi-telegram.env")
    grow("devbox.yaml without openbao-approle.json fails",
         lambda root: add_host_file(root, "devbox", ["something-else"]),
         "secrets/devbox.yaml: missing required key(s): openbao-approle.json")
    grow("homelab.yaml with openbao-approle.json passes",
         lambda root: add_homelab_key(root, APPROLE_KEY), None)
    grow("homelab.yaml with a key outside its allowed set fails",
         lambda root: add_homelab_key(root, "pi-slack-mcp.env"),
         "secrets/homelab.yaml: key(s) not allowed: pi-slack-mcp.env")
    grow("a fleet host's sops file fails",
         lambda root: add_host_file(root, "mumbai", [APPROLE_KEY]),
         "secrets/mumbai.yaml: not a known host file")

    # --- C02: the pending-deletion list and its consumer rule.

    def add_consumer(line):
        def mutate(root):
            (root / "nix" / "services" / "consumer-fixture.nix").write_text(
                "{ ... }:\n{\n  %s\n}\n" % line
            )
        return mutate

    grow("a pending key still read through an EnvironmentFile fails",
         add_consumer('systemd.user.services.x.Service.EnvironmentFile = '
                      '"%h/.config/sops-nix/secrets/pi-telegram.env";'),
         "pi-telegram.env is pending owner deletion but still consumed by "
         "nix/services/consumer-fixture.nix:3")
    grow("a pending key read through config.sops.secrets.<key>.path fails",
         add_consumer('x = config.sops.secrets."pi-whatsapp.env".path;'),
         "pi-whatsapp.env is pending owner deletion but still consumed")
    grow("a pending key with only a declaration and a comment passes",
         add_consumer('sops.secrets."pi-telegram.env".mode = "0400";\n'
                      '  # was %h/.config/sops-nix/secrets/pi-telegram.env'), None)

    def empty_pending_list(root):
        script = root / "scripts" / "test-sops-secrets.py"
        text = script.read_text()
        start = text.index("HOMELAB_PENDING_OWNER_DELETION = frozenset({")
        end = text.index("})", start) + 2
        script.write_text(text[:start] + "HOMELAB_PENDING_OWNER_DELETION = frozenset()" + text[end:])

    grow("with the pending list empty, a leftover env key fails",
         empty_pending_list, "secrets/homelab.yaml: key(s) not allowed: fleet-provision-postgres.env")
    def empty_pending_list_without_approle(root):
        empty_pending_list(root)
        path = root / "secrets" / "homelab.yaml"
        path.write_text("".join(
            line for line in path.read_text().splitlines(keepends=True)
            if not line.startswith(APPROLE_KEY + ":")
        ))

    grow("with the pending list empty, openbao-approle.json is required",
         empty_pending_list_without_approle,
         "secrets/homelab.yaml: missing required key(s): openbao-approle.json")

    def drop_macbook_host(root):
        module = root / "nix" / "services" / "openbao.nix"
        text = module.read_text()
        module.write_text(text.replace('    "macbook"\n  ];', "  ];", 1))

    grow("openbao.nix hosts list drifting from the host files fails",
         drop_macbook_host, "does not match the host files")

    print("sops-secrets selftest: %d case(s) in a throwaway copy\n" % len(cases))
    base = tempfile.mkdtemp(prefix="sops-secrets-selftest-")
    failures = 0
    try:
        for index, (name, mutate, want) in enumerate(cases):
            root = make_copy(Path(base) / str(index))
            mutate(root)
            code, output = run_suite(root)
            if want is None:
                ok = code == 0
                detail = "exit %d" % code
            else:
                ok = code != 0 and want in output
                detail = "exit %d, %s %r" % (
                    code, "found" if want in output else "MISSING", want
                )
            label = "PASS" if ok else "FAIL"
            print("%s %s — %s" % (label, name, detail))
            if not ok:
                failures += 1
                print("\n".join("    " + line for line in output.splitlines()[-12:]))
    finally:
        shutil.rmtree(base, ignore_errors=True)
    total = len(cases)
    print("\nsops-secrets selftest: %d/%d case(s) as expected" % (total - failures, total))
    return 0 if failures == 0 else 1


# --------------------------------------------------------------------------
# main
# --------------------------------------------------------------------------


def main(argv):
    if argv[1:2] == ["--selftest"]:
        return selftest()

    started = time.time()
    print("sops-secrets: %s\n" % ROOT)

    record("secrets/ holds only sops-encrypted yaml", *check_secrets_tree_shape())

    load_yaml = yaml_parser()
    if load_yaml is None:
        reason = "no YAML parser (PyYAML or ruby) available"
        # Parse-dependent checks: SKIP locally, FAIL in CI (STRICT=1).
        for name in ("every secrets yaml has a sops block",
                     "declared sops.secrets names exist in their file",
                     "one access file per host, allowed keys only"):
            record(name, False if STRICT else None, reason)
        if not STRICT:
            record("scripts/sops-check.py passes (just secrets-check)", None, reason)
    else:
        record("every secrets yaml has a sops block", *check_sops_blocks(load_yaml))
        record("declared sops.secrets names exist in their file",
               *check_declared_names(load_yaml))
        record("one access file per host, allowed keys only",
               *check_host_key_sets(load_yaml))

    if load_yaml is not None or STRICT:
        ok, reason, secs = check_guard_script()
        record("scripts/sops-check.py passes (just secrets-check)", ok, reason,
               secs)

    failed = [name for name, state, _ in RESULTS if state is False]
    skipped = [name for name, state, _ in RESULTS if state is None]
    total = time.time() - started
    print()
    if failed:
        print("sops-secrets: %d check(s) failed in %.2f s: %s"
              % (len(failed), total, ", ".join(failed)))
        return 1
    print("sops-secrets: %d check(s) passed, %d skipped in %.2f s"
          % (len(RESULTS) - len(skipped), len(skipped), total))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
