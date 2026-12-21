"""mission on Modal: the bus API, Slack, schedules and agent turns.

    just modal-deploy            # builds bin/mission for linux/amd64, deploys

Runbook: infra/modal/mission/README.md. Every container scales to zero.

  api             mission serve: the HTTPS bus (MISSION_BUS=https://...) and
                  Slack's Events API at /slack/events.
  dispatch_sweep  mission dispatch --once --drain; each agent turn runs in a
                  Modal Sandbox through sandbox_run.py. Spawned by the api
                  after a person writes.
  slack_sync      mission slack sync, one at a time. Spawned after writes.
  tracker_sync    mission tracker sync --once, one at a time: publishes queued
                  mission changes to GitHub or Linear and applies edits made
                  there. Spawned by tick.
  tick            every minute: schedules, then the dispatch, Slack and
                  tracker safety nets.
"""

import os
import subprocess

import modal

from images import REMOTE, base, harness

APP_NAME = os.environ.get("MISSION_MODAL_APP", "mission")
SLACK = os.environ.get("MISSION_SLACK", "1") != "0"
R2 = os.environ.get("MISSION_R2", "1") != "0"
GITHUB = os.environ.get("MISSION_GITHUB", "1") != "0"
LINEAR = os.environ.get("MISSION_LINEAR", "1") != "0"
SWEEP_TIMEOUT_S = int(os.environ.get("MISSION_SWEEP_TIMEOUT_S", "3600"))
PORT = 8000

app = modal.App(APP_NAME)

db = modal.Secret.from_name("mission-db", required_keys=["MISSION_BUS"])
r2 = [modal.Secret.from_name("mission-r2", required_keys=["MISSION_R2_ACCOUNT_ID", "MISSION_R2_BUCKET", "MISSION_R2_ACCESS_KEY_ID", "MISSION_R2_SECRET_ACCESS_KEY"])] if R2 else []
store = [db, *r2]
tokens = modal.Secret.from_name("mission-bus-tokens", required_keys=["MISSION_BUS_TOKENS"])
github = [modal.Secret.from_name("mission-github-app", required_keys=["MISSION_GITHUB_APP_ID", "MISSION_GITHUB_APP_PRIVATE_KEY", "MISSION_GITHUB_INSTALLATION_ID"])] if GITHUB else []
linear = [modal.Secret.from_name("mission-linear", required_keys=["MISSION_LINEAR_CLIENT_ID", "MISSION_LINEAR_CLIENT_SECRET", "MISSION_LINEAR_REFRESH_TOKEN", "MISSION_LINEAR_STATE_KEY"])] if LINEAR else []
slack = [modal.Secret.from_name("mission-slack", required_keys=["MISSION_SLACK_SIGNING_SECRET", "MISSION_SLACK_BOT_TOKEN", "MISSION_SLACK_CONFIG_YAML"])] if SLACK else []

# Settings every container shares; nothing secret.
ENV = {
    "MISSION_MODAL_APP": APP_NAME,
    "MISSION_SLACK": "1" if SLACK else "0",
    "MISSION_PG_POOL": "4",
    "MISSION_BLOB_CACHE": "/tmp/mission-blobs",
    "XDG_CONFIG_HOME": "/tmp/mission-config",
    "USER": "mission",
    "MISSION_ACTOR": "",
    "MISSION_DISPATCH_CONFIG": f"{REMOTE}/dispatch.yaml",
    "MISSION_DISPATCH_RUNNER": f"python {REMOTE}/sandbox_run.py",
    "MISSION_SANDBOX_CPU": os.environ.get("MISSION_SANDBOX_CPU", "1.0"),
    "MISSION_SANDBOX_MEMORY_MB": os.environ.get("MISSION_SANDBOX_MEMORY_MB", "2048"),
    "MISSION_SANDBOX_TIMEOUT_S": os.environ.get("MISSION_SANDBOX_TIMEOUT_S", "960"),
    "MISSION_SANDBOX_SECRETS": os.environ.get("MISSION_SANDBOX_SECRETS", "mission-models"),
}


def prepare():
    """Write slack.yaml from its secret and make the dispatch workdir."""
    if SLACK:
        path = os.path.join(ENV["XDG_CONFIG_HOME"], "mission", "slack.yaml")
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            f.write(os.environ["MISSION_SLACK_CONFIG_YAML"])
    os.makedirs("/work", exist_ok=True)


def mission(*args, check=True):
    print("+ mission", " ".join(args), flush=True)
    return subprocess.run(["mission", *args], check=check)


def public_bus():
    return os.environ.get("MISSION_PUBLIC_BUS") or modal.Function.from_name(APP_NAME, "api").get_web_url()


@app.function(image=base, secrets=[*store, tokens, *slack], env=ENV, min_containers=0, scaledown_window=300, timeout=3600)
@modal.concurrent(max_inputs=100)
@modal.web_server(PORT, startup_timeout=60)
def api():
    prepare()
    env = dict(os.environ, MISSION_WAKE=f"python {REMOTE}/wake.py")
    if not SLACK:
        env.pop("MISSION_SLACK_SIGNING_SECRET", None)
    subprocess.Popen(["mission", "serve", "--listen", f"0.0.0.0:{PORT}"], env=env)


def sweep():
    os.environ["MISSION_PUBLIC_BUS"] = public_bus()
    os.chdir("/work")
    mission("dispatch", "--once", "--drain", "--json", check=False)


@app.function(image=base, secrets=[*store, tokens, *slack, *github, *linear], env=ENV, timeout=SWEEP_TIMEOUT_S)
def dispatch_sweep():
    prepare()
    sweep()
    if SLACK:
        slack_sync.spawn()


@app.function(image=base, secrets=[*store, *slack], env=ENV, max_containers=1, timeout=300)
def slack_sync():
    if not SLACK:
        return
    prepare()
    mission("slack", "sync", check=False)


@app.function(image=base, secrets=[*store, *github, *linear], env=ENV, max_containers=1, timeout=300)
def tracker_sync():
    if not (GITHUB or LINEAR):
        return
    prepare()
    mission("tracker", "sync", "--once", "--json", check=False)


@app.function(image=base, secrets=[*store, tokens, *slack, *github, *linear], env=ENV, schedule=modal.Cron("* * * * *"), timeout=SWEEP_TIMEOUT_S)
def tick():
    prepare()
    mission("schedules", "run", "--json", check=False)
    if SLACK:
        slack_sync.spawn()
    tracker_sync.spawn()
    sweep()


# Built at deploy so a bad harness image fails `modal deploy`, not the first
# agent turn; sandboxes reuse the cached build.
@app.function(image=harness, timeout=60)
def harness_versions():
    for cmd in (["pi", "--version"], ["claude", "--version"], ["codex", "--version"], ["mission", "--help"]):
        subprocess.run(cmd, check=False, capture_output=cmd[0] == "mission")
