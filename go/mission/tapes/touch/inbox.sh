#!/usr/bin/env bash
set -euo pipefail
mission actors register >/dev/null
mission post general "Welcome to the bridge." --as commander >/dev/null
mission post ops "@aviral can you review the deploy plan?" --as commander >/dev/null
mission post ops "@aviral the canary is green" --as captain-demo >/dev/null
mission post ops "@aviral please sign off on the rollback" --as commander >/dev/null
