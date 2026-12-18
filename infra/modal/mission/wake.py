#!/usr/bin/env python3
"""MISSION_WAKE for `mission serve` on Modal: `python wake.py person|agent`.

A person's write may tag an agent, so it spawns a dispatch sweep; any write
spawns a Slack sync when Slack is on. The one-minute cron is the safety net
for a lost spawn.
"""

import os
import sys

APP_NAME = os.environ.get("MISSION_MODAL_APP", "mission")


def targets(kind, env=os.environ):
    out = []
    if kind == "person":
        out.append("dispatch_sweep")
    if env.get("MISSION_SLACK", "1") != "0":
        out.append("slack_sync")
    return out


def main(argv):
    import modal

    kind = argv[0] if argv else "person"
    for name in targets(kind):
        modal.Function.from_name(APP_NAME, name).spawn()
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
