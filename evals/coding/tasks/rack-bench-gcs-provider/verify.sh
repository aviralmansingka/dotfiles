#!/usr/bin/env bash
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 1

git checkout 8c8008b5689aa20e923532a39bf1bbed7e365ad6 -- tests/test_bench.py tests/test_bench_internet_latency.py tests/test_bench_internet_path.py tests/test_bench_internet_transfer.py tests/test_bench_s3client.py || exit 1

ok=0
for attempt in 1 2; do
  if uv run --offline --python 3.14 --no-project python -m unittest discover -s tests -q; then ok=1; break; fi
  echo "attempt ${attempt} failed; retrying once"
done
[ "$ok" = 1 ] || exit 1

echo "VERIFY PASS: rack-bench-gcs-provider"
