#!/usr/bin/env bash
# Paths: ops/provision/** nix/services/openbao.nix nix/services/openbao-fleet-host-policy.hcl nix/services/openbao-host-shared.json scripts/test-provision.sh scripts/bootstrap.sh
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
DIR="$REPO/ops/provision"

STEP_PASS=0
STEP_FAIL=0
TOTAL_STEPS=7

now_ms() {
    local t
    t="$(date +%s%N 2>/dev/null || true)"
    case "$t" in
        ''|*N) t="$(( $(date +%s) * 1000 ))" ;;
        *) t="$(( t / 1000000 ))" ;;
    esac
    printf '%s' "$t"
}

summary() {
    local elapsed
    elapsed="$(( $(now_ms) - START_MS ))"
    echo "== provision: $STEP_PASS pass, $STEP_FAIL fail of $TOTAL_STEPS steps (${elapsed} ms) =="
}

run_step() {
    local label="$1" display="$2"
    shift 2
    local out rc=0
    out="$("$@" 2>&1)" || rc=$?
    if [ "$rc" -eq 0 ]; then
        STEP_PASS=$((STEP_PASS + 1))
        echo "PASS $label: $display"
        return 0
    fi
    STEP_FAIL=$((STEP_FAIL + 1))
    echo "FAIL $label: $display (exit $rc)"
    if [ -n "$out" ]; then
        printf '%s\n' "$out" | sed 's/^/    /'
    fi
    summary
    echo "FAILED step: $label ($display)"
    exit 1
}

gofmt_clean() {
    local out
    out="$(gofmt -l .)"
    if [ -n "$out" ]; then
        echo "unformatted files, run: gofmt -w ."
        printf '%s\n' "$out"
        return 1
    fi
    return 0
}

START_MS="$(now_ms)"

if [ -n "${PROVISION_LIVE_AWS:-}" ]; then
    echo "FAIL guard PROVISION_LIVE_AWS: it is set and non-empty ('$PROVISION_LIVE_AWS')."
    echo "This suite never creates a cloud resource. Unset it to run offline."
    summary
    exit 1
fi

if [ -n "${AWS_PROFILE:-}" ]; then
    echo "FAIL guard AWS_PROFILE: it is set and non-empty ('$AWS_PROFILE')."
    echo "This suite never creates a cloud resource. Unset it to run offline."
    summary
    exit 1
fi

echo "== ops/provision offline checks =="

if [ ! -d "$DIR" ]; then
    echo "FAIL layout: $DIR does not exist"
    STEP_FAIL=$((STEP_FAIL + 1))
    summary
    exit 1
fi

cd "$DIR"

run_step build    "go build ./..."                 go build ./...
run_step gofmt    "gofmt -l ."                     gofmt_clean
run_step vet      "go vet ./..."                   go vet ./...
run_step test     "go test -count=1 ./..."         go test -count=1 ./...
run_step race     "go test -race -count=1 ./..."   go test -race -count=1 ./...
run_step tidy     "go mod tidy -diff"              go mod tidy -diff
run_step live     "go build -tags=integration ./..." go build -tags=integration ./...

summary
