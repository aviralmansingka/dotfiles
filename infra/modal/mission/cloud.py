"""Stand up the mission Modal app's secrets from one local env file.

    python3 cloud.py secrets [ENV_FILE]   # default ~/.config/mission/cloud.env
    python3 cloud.py secrets --env        # the same keys from the environment (bao-exec)
    python3 cloud.py api-url              # the deployed api URL

Runbook: infra/modal/mission/README.md.
"""

import json
import os
import re
import secrets
import shutil
import stat
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]

DB = ["MISSION_BUS"]
R2 = ["MISSION_R2_ACCOUNT_ID", "MISSION_R2_BUCKET", "MISSION_R2_ACCESS_KEY_ID", "MISSION_R2_SECRET_ACCESS_KEY"]
SLACK = ["MISSION_SLACK_SIGNING_SECRET", "MISSION_SLACK_BOT_TOKEN"]
GITHUB_APP = ["MISSION_GITHUB_APP_ID", "MISSION_GITHUB_APP_PRIVATE_KEY", "MISSION_GITHUB_INSTALLATION_ID"]
LINEAR = ["MISSION_LINEAR_CLIENT_ID", "MISSION_LINEAR_CLIENT_SECRET", "MISSION_LINEAR_REFRESH_TOKEN", "MISSION_LINEAR_STATE_KEY"]
SETTINGS = ["MISSION_BUS_TOKENS", "MISSION_BUS_USER", "MISSION_SLACK_CONFIG", "MISSION_SLACK_CONFIG_YAML"]
CONTROL_PREFIXES = ("MISSION_", "MODAL_", "BAO_", "VAULT_")
MODEL_KEY = re.compile(r"^[A-Z][A-Z0-9_]*_(API_KEY|AUTH_TOKEN|OAUTH_TOKEN)$")

HINTS = {
    "mission-r2": "deploy with MISSION_R2=0 to keep attachments in Postgres",
    "mission-slack": "deploy with MISSION_SLACK=0",
    "mission-github-app": "agent turns get no GitHub token; deploy with MISSION_GITHUB=0",
    "mission-linear": "agent turns get no Linear token; deploy with MISSION_LINEAR=0",
    "mission-models": "agent turns get no model API keys; deploy with MISSION_SANDBOX_SECRETS= if your harnesses need none",
}


class Refused(Exception):
    pass


def config_dir(env):
    base = env.get("XDG_CONFIG_HOME") or os.path.join(env.get("HOME") or str(Path.home()), ".config")
    return Path(base) / "mission"


def parse_env_file(text):
    values = {}
    for n, raw in enumerate(text.splitlines(), 1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[len("export "):].lstrip()
        key, sep, value = line.partition("=")
        key = key.strip()
        if not sep or not key or not (key[0].isalpha() or key[0] == "_") or not all(c.isalnum() or c == "_" for c in key):
            raise Refused(f"line {n}: expected KEY=VALUE")
        value = value.strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in "'\"":
            value = value[1:-1]
        if key in values:
            raise Refused(f"line {n}: {key} is set twice")
        values[key] = value
    return values


def read_env_file(path):
    path = Path(path).expanduser()
    try:
        st = path.stat()
    except FileNotFoundError:
        raise Refused(f"{path} does not exist; create it with the keys in infra/modal/mission/README.md")
    if not stat.S_ISREG(st.st_mode):
        raise Refused(f"{path} is not a regular file")
    if st.st_mode & 0o077:
        raise Refused(f"{path} is readable by others (mode {stat.S_IMODE(st.st_mode):04o}); run chmod 600 {path}")
    if path.resolve().is_relative_to(ROOT):
        raise Refused(f"{path} is inside the repository; keep it outside, e.g. in ~/.config/mission/")
    return parse_env_file(path.read_text())


def group(values, name, keys):
    present = [k for k in keys if values.get(k)]
    if present and len(present) != len(keys):
        missing = ", ".join(k for k in keys if k not in present)
        raise Refused(f"{name} needs all of {', '.join(keys)}; missing {missing}")
    return {k: values[k] for k in keys} if present else None


def remote_token(path):
    if not path.exists():
        return ""
    for line in path.read_text().splitlines():
        line = line.strip()
        if line.startswith("export "):
            line = line[len("export "):].lstrip()
        if line.startswith("MISSION_BUS_TOKEN="):
            return line.split("=", 1)[1].strip().strip("'\"")
    return ""


def write_remote_token(path, token):
    lines = []
    if path.exists():
        lines = [l for l in path.read_text().splitlines()
                 if not l.strip().removeprefix("export ").lstrip().startswith("MISSION_BUS_TOKEN=")]
    lines.append(f"MISSION_BUS_TOKEN={token}")
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write("\n".join(lines) + "\n")
    os.chmod(path, 0o600)


def plan(values, env):
    known = set(DB + R2 + SLACK + SETTINGS + GITHUB_APP + LINEAR)
    unknown = sorted(k for k in values if k.startswith("MISSION_") and k not in known)
    if unknown:
        raise Refused(f"unknown key {', '.join(unknown)}; the README lists the keys this file takes")
    if not values.get("MISSION_BUS", "").startswith(("postgres://", "postgresql://")):
        raise Refused("MISSION_BUS must be the postgres:// URL of the database")
    out = {"mission-db": {"MISSION_BUS": values["MISSION_BUS"]}}
    notes = []

    raw = values.get("MISSION_BUS_TOKENS")
    if raw:
        try:
            tokens = json.loads(raw)
        except ValueError:
            raise Refused("MISSION_BUS_TOKENS is not JSON; it maps each principal to its token")
        if not isinstance(tokens, dict) or not tokens or not all(isinstance(k, str) and k and isinstance(v, str) and v for k, v in tokens.items()):
            raise Refused("MISSION_BUS_TOKENS must be a JSON object of principal to non-empty token")
        out["mission-bus-tokens"] = {"MISSION_BUS_TOKENS": raw}
        notes.append(f"put your own token in {config_dir(env) / 'remote.env'} as MISSION_BUS_TOKEN=")
    else:
        user = values.get("MISSION_BUS_USER") or env.get("USER") or ""
        if not user or "/" in user:
            raise Refused("set MISSION_BUS_USER (or USER) to the user the generated token acts as")
        out["mission-bus-tokens"] = None
        out["user"] = user

    r2 = group(values, "mission-r2", R2)
    if r2:
        out["mission-r2"] = r2

    github = group(values, "mission-github-app", GITHUB_APP)
    if github:
        out["mission-github-app"] = github

    linear = group(values, "mission-linear", LINEAR)
    if linear:
        out["mission-linear"] = linear

    models = {k: v for k, v in values.items() if not k.startswith(CONTROL_PREFIXES) and v}
    if models:
        out["mission-models"] = models

    slack = group(values, "mission-slack", SLACK)
    if slack:
        yaml = values.get("MISSION_SLACK_CONFIG_YAML")
        if not yaml:
            cfg = Path(values.get("MISSION_SLACK_CONFIG") or config_dir(env) / "slack.yaml").expanduser()
            if not cfg.is_file():
                raise Refused(f"mission-slack needs the bridge config: {cfg} is missing; set MISSION_SLACK_CONFIG")
            yaml = cfg.read_text()
        out["mission-slack"] = {**slack, "MISSION_SLACK_CONFIG_YAML": yaml}
    return out, notes


def scrub(text, values):
    for v in sorted(values, key=len, reverse=True):
        if len(v) >= 4:
            text = text.replace(v, "***")
    return text


def create(modal, name, keys, workdir, hidden):
    path = os.path.join(workdir, name + ".json")
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        with os.fdopen(fd, "w") as f:
            json.dump(keys, f)
        p = subprocess.run([modal, "secret", "create", "--force", name, "--from-json", path],
                           capture_output=True, text=True, stdin=subprocess.DEVNULL)
    finally:
        os.remove(path)
    if p.returncode != 0:
        detail = scrub((p.stderr or p.stdout).strip(), hidden)
        raise Refused(f"modal secret create {name} failed ({p.returncode}): {detail}")
    print(f"created {name} ({', '.join(keys)})")


def env_values(env):
    known = set(DB + R2 + SLACK + SETTINGS + GITHUB_APP + LINEAR)
    values = {k: v for k, v in env.items() if v and (k in known or (MODEL_KEY.match(k) and not k.startswith(CONTROL_PREFIXES)))}
    if not values.get("MISSION_BUS_TOKENS"):
        raise Refused("--env needs MISSION_BUS_TOKENS; just mission-cloud-init writes it to shared/mission-cloud")
    return values


def cmd_secrets(args, env):
    if args == ["--env"]:
        values = env_values(env)
    else:
        path = args[0] if args else env.get("MISSION_CLOUD_ENV") or config_dir(env) / "cloud.env"
        values = read_env_file(path)
    out, notes = plan(values, env)
    if args == ["--env"]:
        notes = []
    remote = config_dir(env) / "remote.env"
    generated = None
    if out["mission-bus-tokens"] is None:
        token = remote_token(remote) or secrets.token_hex(32)
        generated = token
        out["mission-bus-tokens"] = {"MISSION_BUS_TOKENS": json.dumps({out["user"]: token})}
    hidden = [v for g in out.values() if isinstance(g, dict) for v in g.values()]
    modal = shutil.which("modal", path=env.get("PATH"))
    if not modal:
        raise Refused("the modal CLI is not on PATH; pip install modal && modal setup")
    if generated is not None:
        write_remote_token(remote, generated)
        print(f"wrote the token for {out['user']} to {remote} (MISSION_BUS_TOKEN, mode 600)")
    with tempfile.TemporaryDirectory(prefix="mission-secrets-") as workdir:
        os.chmod(workdir, 0o700)
        for name in ("mission-db", "mission-bus-tokens", "mission-r2", "mission-models", "mission-slack", "mission-github-app", "mission-linear"):
            if name in out:
                create(modal, name, out[name], workdir, hidden)
            else:
                print(f"skipped {name}: {HINTS[name]}")
    for note in notes:
        print(note)
    if args != ["--env"]:
        print("next: just modal-deploy, then just modal-smoke")
    return 0


def cmd_api_url(env):
    if env.get("MISSION_API_URL"):
        print(env["MISSION_API_URL"])
        return 0
    app = env.get("MISSION_MODAL_APP", "mission")
    probe = f"import modal; print(modal.Function.from_name({app!r}, 'api').get_web_url())"
    try:
        import modal  # noqa: F401
        cmd = [sys.executable, "-c", probe]
    except ImportError:
        if not shutil.which("uv"):
            raise Refused("install modal (pip install modal) or set MISSION_API_URL to the api URL")
        cmd = ["uv", "run", "--quiet", "--no-project", "--with", "modal", "python", "-c", probe]
    p = subprocess.run(cmd, capture_output=True, text=True)
    url = p.stdout.strip()
    if p.returncode != 0 or not url.startswith("https://"):
        raise Refused(f"could not find the api URL of the {app} app; is it deployed? {p.stderr.strip()[-400:]}")
    print(url)
    return 0


def main(argv, env):
    try:
        if argv[:1] == ["secrets"] and len(argv) <= 2:
            return cmd_secrets(argv[1:], env)
        if argv == ["api-url"]:
            return cmd_api_url(env)
        print(__doc__.strip(), file=sys.stderr)
        return 2
    except Refused as e:
        print(f"cloud.py: {e}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:], os.environ))
