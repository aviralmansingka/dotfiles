"""Container images for the mission Modal app.

app.py and sandbox_run.py (inside the dispatch container) both build these.
The definitions depend only on files under this directory, so the harness
image built at deploy time and the one a sweep asks for hash the same and
Modal reuses the cached build.
"""

from pathlib import Path

import modal

HERE = Path(__file__).resolve().parent
BIN = HERE / "bin" / "mission"  # `just modal-build` writes it (linux/amd64)
PI_EXTENSION = HERE / "bin" / "pi" / "opengateway.ts"
PI_SETTINGS = HERE / "pi-settings.json"
GIT_HELPER = HERE / "git-credential-mission-github"
PI_AGENT = "/root/.pi/agent"
REMOTE = "/root/mission"  # where this directory lands inside containers

PI_VERSION = "1.7.0"  # matches nix/packages/pi
CLAUDE_CODE_VERSION = "latest"
CODEX_VERSION = "latest"
GH_APT = "https://cli.github.com/packages"
GH_KEYRING = "/usr/share/keyrings/githubcli-archive-keyring.gpg"

base = (
    modal.Image.debian_slim(python_version="3.12")
    .apt_install("ca-certificates", "git", "curl")
    .add_local_dir(HERE, REMOTE, copy=True, ignore=["__pycache__", "**/*.pyc", "README.md"])
    .run_commands(f"install -m 0755 {REMOTE}/bin/mission /usr/local/bin/mission")
)

# Agent turns run here: the harnesses, git, gh, and the mission CLI so an agent
# can read the thread and fetch attachments through the HTTPS bus.
harness = (
    modal.Image.debian_slim(python_version="3.12")
    .apt_install("ca-certificates", "git", "curl", "ripgrep", "jq", "nodejs", "npm")
    .run_commands(
        f"curl -fsSL {GH_APT}/githubcli-archive-keyring.gpg -o {GH_KEYRING}",
        f"echo 'deb [arch=amd64 signed-by={GH_KEYRING}] {GH_APT} stable main' > /etc/apt/sources.list.d/github-cli.list",
        "apt-get update && apt-get install -y gh && rm -rf /var/lib/apt/lists/*",
        f"npm install -g @earendil-works/pi-coding-agent@{PI_VERSION}"
        f" @anthropic-ai/claude-code@{CLAUDE_CODE_VERSION} @openai/codex@{CODEX_VERSION}",
    )
    .add_local_file(GIT_HELPER, "/usr/local/bin/git-credential-mission-github", copy=True)
    .run_commands(
        "chmod 0755 /usr/local/bin/git-credential-mission-github",
        "git config --system credential.https://github.com.helper mission-github",
        "git config --system credential.https://github.com.useHttpPath false",
    )
    .add_local_file(BIN, "/usr/local/bin/mission", copy=True)
    .add_local_file(PI_EXTENSION, f"{PI_AGENT}/extensions/opengateway.ts", copy=True)
    .add_local_file(PI_SETTINGS, f"{PI_AGENT}/settings.json", copy=True)
)
