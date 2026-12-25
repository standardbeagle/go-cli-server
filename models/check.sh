#!/bin/bash
# Checks every model here with statewalk and TLC, and that every variant under
# unprotected/ (the same model without its protection) breaks an invariant.
#   models/check.sh OUT_DIR
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=${1:?usage: models/check.sh OUT_DIR}
mkdir -p "$out"
for model in "$here"/*.kdl; do
  name=$(basename "$model" .kdl)
  for step in check tlc; do
    statewalk $step "$model" --out "$out/$name-$step"
    echo "PASS $step $name"
    rc=0
    statewalk $step "$here/unprotected/$name.kdl" --out "$out/unprotected-$name-$step" --json >"$out/unprotected-$name-$step.txt" 2>&1 || rc=$?
    if [ $rc -ne 1 ] || ! grep -rqE '"kind": *"invariant"|Invariant .* is violated' "$out/unprotected-$name-$step" "$out/unprotected-$name-$step.txt"; then
      cat "$out/unprotected-$name-$step.txt"
      echo "FAIL $step unprotected/$name: exit $rc, expected a broken invariant"
      exit 1
    fi
    echo "PASS $step unprotected/$name breaks as expected"
  done
done
