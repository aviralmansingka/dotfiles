# The Pi wrapper's Open Gateway prelude. `nix/packages/pi/default.nix` passes it
# to `makeWrapper --run`, so it runs in the wrapper process before the CLI starts
# and the key reaches exactly one process: the agent this wrapper becomes.
#
# Loud failure is the contract. The prelude used to read `if [ -r <file> ]` and
# say nothing otherwise, so a host whose sops activation had not delivered the
# file (a missing or wrong age identity, a failed `sops-nix.service`) started Pi
# with no key, no message, and a model entry that fails at the first call. The
# absence is now an error at the first `pi` command, and it names both halves of
# the cause.
#
# `PI_OPENGATEWAY_ENV` is set by the wrapper (`--set`) to the sops-nix path of
# `pi-opengateway.env`; the guard is about the file, not about this snippet.
#
# An `OPENGATEWAY_API_KEY` that is already in the environment wins: that is how a
# host with no sops file at all (a workstation run, a one-off) still works, and it
# is the reason the check is "unset *and* no file" rather than "no file".
if [ -z "${OPENGATEWAY_API_KEY:-}" ]; then
  if [ -n "${PI_OPENGATEWAY_ENV:-}" ] && [ -r "$PI_OPENGATEWAY_ENV" ]; then
    set -a
    . "$PI_OPENGATEWAY_ENV"
    set +a
  fi
  if [ -z "${OPENGATEWAY_API_KEY:-}" ]; then
    printf '%s\n' \
      "pi: OPENGATEWAY_API_KEY is unset and the sops env file ${PI_OPENGATEWAY_ENV:-<unset>} is not readable or holds no key." \
      "pi: the sops activation that deploys pi-opengateway.env did not run (is ~/.config/sops/age/keys.txt present and a recipient of secrets/fleet-hosts.yaml?), or export OPENGATEWAY_API_KEY yourself." \
      >&2
    exit 1
  fi
fi
