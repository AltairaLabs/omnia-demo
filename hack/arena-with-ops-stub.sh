#!/usr/bin/env bash
# Run a PromptArena kit against the real Wrenmoor ops stub
# (services/mortgage-underwriting), with a FRESH stub for every scenario run:
# the stub keeps state (a rollback resolves an alert), so one scenario must
# never see what another did.
#
#   hack/arena-with-ops-stub.sh CONFIG [--repeat N] [--scenario a,b] [promptarena run flags...]
#
# Runs each scenario in CONFIG (or in --scenario) N times (default 1) with
# --provider openai, and fails if any run fails: a scenario that passes 4 runs
# in 5 has a defect an audience will meet. Needs OPENAI_API_KEY. Results go to
# $OUT (default out/arena-with-ops-stub), one directory per run, and a summary
# is printed at the end.
set -euo pipefail

usage() { echo "usage: $0 CONFIG [--repeat N] [--scenario a,b] [promptarena flags...]" >&2; exit 2; }
[ $# -ge 1 ] || usage
config=$1; shift
repeat=1
scenarios=""
extra=()
while [ $# -gt 0 ]; do
  case $1 in
    --repeat) repeat=$2; shift 2 ;;
    --scenario) scenarios=$2; shift 2 ;;
    *) extra+=("$1"); shift ;;
  esac
done
[ -f "$config" ] || { echo "no such config: $config" >&2; exit 2; }

root=$(cd "$(dirname "$0")/.." && pwd)
config=$(cd "$(dirname "$config")" && pwd)/$(basename "$config")
out=${OUT:-$root/out/arena-with-ops-stub}
addr=127.0.0.1:18650
work=$(mktemp -d)
trap 'kill "${stub:-}" 2>/dev/null || true; rm -rf "$work"' EXIT

# The scenarios: --scenario, or every metadata.name the config lists.
if [ -z "$scenarios" ]; then
  dir=$(dirname "$config")
  names=()
  while read -r f; do
    names+=("$(sed -n 's/^  name: *//p' "$dir/$f" | head -n 1)")
  done < <(sed -n 's/^ *- file: *\(scenarios\/.*\)$/\1/p' "$config")
  scenarios=$(IFS=,; echo "${names[*]}")
fi
[ -n "$scenarios" ] || { echo "no scenarios found in $config" >&2; exit 2; }

echo "==> building the ops stub"
go build -C "$root" -o "$work/ops-stub" ./services/mortgage-underwriting

start_stub() {
  "$work/ops-stub" -addr "$addr" >"$work/stub.log" 2>&1 &
  stub=$!
  for _ in $(seq 50); do
    if curl -fsS -o /dev/null -X POST -d '{}' "http://$addr/ops/alerts" 2>/dev/null; then return 0; fi
    sleep 0.1
  done
  echo "ops stub did not start:" >&2; cat "$work/stub.log" >&2; exit 1
}
stop_stub() { kill "$stub" 2>/dev/null || true; wait "$stub" 2>/dev/null || true; stub=""; }

mkdir -p "$out"
summary=$out/summary.txt
: >"$summary"
failed=0
IFS=, read -r -a list <<<"$scenarios"
for sc in "${list[@]}"; do
  for i in $(seq "$repeat"); do
    start_stub
    run=$out/$sc-$i
    rm -rf "$run"
    if (cd "$(dirname "$config")" && promptarena run --config "$config" --provider openai \
          --ci --formats json --scenario "$sc" --out "$run" "${extra[@]}") >"$run.log" 2>&1; then
      echo "PASS $sc #$i" | tee -a "$summary"
    else
      echo "FAIL $sc #$i  (see $run.log)" | tee -a "$summary"
      failed=$((failed + 1))
    fi
    cp "$work/stub.log" "$run.stub.log"
    stop_stub
  done
done

echo "==> $(grep -c '^PASS' "$summary") passed, $failed failed ($summary)"
[ "$failed" -eq 0 ]
