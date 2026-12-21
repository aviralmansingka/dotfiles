#!/usr/bin/env python3
"""Run one harness argv in a Modal Sandbox: MISSION_DISPATCH_RUNNER.

`mission dispatch` calls `python sandbox_run.py ARGV...` with the job in the
environment (see `mission dispatch --help`). The sandbox gets the model keys
secret, the public bus URL, this actor's bus token and the turn's short-lived
GitHub and Linear tokens, nothing else. Harness
state (pi, claude and codex session files) goes in as the tarball at
$MISSION_DISPATCH_STATE_IN and comes back to $MISSION_DISPATCH_STATE_OUT, and
is unpacked under $HOME here too, so dispatch finds a codex session by its
file. Both sides run as root, so session paths match.
"""

import base64
import datetime
import json
import os
import shlex
import subprocess
import sys

MARKER = "\x1eMISSION-STATE "
STATE_DIRS = (".pi/agent/sessions", ".claude/projects", ".codex/sessions")
APP_NAME = os.environ.get("MISSION_MODAL_APP", "mission")
GRANTED = (
    "GH_TOKEN", "GITHUB_TOKEN", "MISSION_GITHUB_REPOS", "MISSION_GITHUB_TOKEN_EXPIRES",
    "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
    "LINEAR_API_KEY", "LINEAR_TOKEN_EXPIRES",
)
EXPIRIES = ("MISSION_GITHUB_TOKEN_EXPIRES", "LINEAR_TOKEN_EXPIRES")


def config(env=os.environ):
    return {
        "cpu": float(env.get("MISSION_SANDBOX_CPU", "1.0")),
        "memory": int(env.get("MISSION_SANDBOX_MEMORY_MB", "2048")),
        "timeout": int(env.get("MISSION_SANDBOX_TIMEOUT_S", "960")),
        "secrets": [s for s in env.get("MISSION_SANDBOX_SECRETS", "mission-models").split(",") if s],
    }


def actor_token(actor, tokens):
    """The narrowest token for actor: its own, else its user's. Never admin."""
    if actor in tokens:
        return tokens[actor]
    user = actor.split("/", 1)[0]
    if "/" in actor and user in tokens:
        return tokens[user]
    return ""


def local_files(argv):
    """Files an argv names as @PATH (pi's brief), which the sandbox lacks."""
    out = {}
    for a in argv:
        if a.startswith("@") and os.path.isfile(a[1:]):
            with open(a[1:], "rb") as f:
                out[a[1:]] = f.read()
    return out


def script(argv, workdir, has_state, files=None):
    """The bash the sandbox runs: unpack state from stdin, write the files the
    argv names, run the harness, print its reply, then one marker line with
    the new state."""
    lines = [
        "set -u",
        f"mkdir -p {shlex.quote(workdir)}",
    ]
    for path, data in (files or {}).items():
        lines += [
            f"mkdir -p {shlex.quote(os.path.dirname(path))}",
            f"base64 -d > {shlex.quote(path)} <<'MISSION_FILE'",
            base64.b64encode(data).decode(),
            "MISSION_FILE",
        ]
    if has_state:
        lines.append('base64 -d | tar -xzf - -C "$HOME"')
    lines += [
        f"cd {shlex.quote(workdir)}",
        f"{shlex.join(argv)} </dev/null >/tmp/reply",
        "code=$?",
        "cat /tmp/reply",
        'cd "$HOME"',
        "dirs=''",
        f"for d in {' '.join(STATE_DIRS)}; do [ -e \"$d\" ] && dirs=\"$dirs $d\"; done",
        "printf '\\n\\036MISSION-STATE '",
        "if [ -n \"$dirs\" ]; then tar -czf - $dirs | base64 -w0; fi",
        "exit $code",
    ]
    return "\n".join(lines)


def split_output(out):
    """The reply and the state tarball bytes from the sandbox's stdout."""
    reply, sep, state = out.rpartition("\n" + MARKER)
    if not sep:
        return out, b""
    return reply, base64.b64decode(state.strip() or b"")


def sandbox_env(env=os.environ):
    actor = env["MISSION_DISPATCH_ACTOR"]
    tokens = json.loads(env.get("MISSION_BUS_TOKENS", "{}"))
    out = {
        "MISSION_DISPATCH_ACTOR": actor,
        "MISSION_DISPATCH_THREAD": env.get("MISSION_DISPATCH_THREAD", ""),
        "MISSION_BUS": env.get("MISSION_PUBLIC_BUS", ""),
        "MISSION_BUS_TOKEN": actor_token(actor, tokens),
        "USER": actor.split("/", 1)[0],
        "MISSION_ACTOR": actor.split("/", 1)[1] if "/" in actor else "",
    }
    out.update({k: env.get(k, "") for k in GRANTED})
    return {k: v for k, v in out.items() if v}


def outlives(env, timeout, now=None):
    """The granted tokens that expire before a sandbox started now could end."""
    now = now or datetime.datetime.now(datetime.timezone.utc)
    end = now + datetime.timedelta(seconds=timeout)
    late = []
    for key in EXPIRIES:
        if env.get(key):
            at = datetime.datetime.fromisoformat(env[key].replace("Z", "+00:00"))
            if at < end:
                late.append(f"{key} is {env[key]}, before the {timeout}s sandbox timeout ends; lower MISSION_SANDBOX_TIMEOUT_S")
    return late


def main(argv):
    import modal

    from images import harness

    env = os.environ
    cfg = config(env)
    late = outlives(env, cfg["timeout"])
    if late:
        print("; ".join(late), file=sys.stderr)
        return 1
    state_in = env.get("MISSION_DISPATCH_STATE_IN", "")
    app = modal.App.lookup(APP_NAME, create_if_missing=True)
    sb = modal.Sandbox.create(
        "bash", "-c", script(argv, os.getcwd(), bool(state_in), local_files(argv)),
        app=app, image=harness, env=sandbox_env(env),
        secrets=[modal.Secret.from_name(s) for s in cfg["secrets"]],
        cpu=cfg["cpu"], memory=cfg["memory"], timeout=cfg["timeout"],
    )
    if state_in:
        with open(state_in, "rb") as f:
            sb.stdin.write(base64.b64encode(f.read()))
    sb.stdin.write_eof()
    sb.stdin.drain()
    out = sb.stdout.read()
    err = sb.stderr.read()
    sb.wait(raise_on_termination=False)
    reply, state = split_output(out)
    if state:
        out_path = env.get("MISSION_DISPATCH_STATE_OUT", "")
        if out_path:
            with open(out_path, "wb") as f:
                f.write(state)
        subprocess.run(["tar", "-xzf", "-", "-C", os.path.expanduser("~")], input=state, check=False)
    sys.stdout.write(reply)
    sys.stderr.write(err)
    return sb.returncode if sb.returncode is not None else 1


if __name__ == "__main__":
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    sys.exit(main(sys.argv[1:]))
