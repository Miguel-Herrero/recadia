#!/usr/bin/env bash
# AC: two runs with the same seed plan the same sequence of actions; a different seed plans a different one; the plan is compared, not timings.
set -euo pipefail
export GOWORK=off
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
go -C services/city-sim build -o "$work/city-sim" ./cmd/city-sim
sim() { "$work/city-sim" "$@"; }
dir="$PWD/services/city-sim/scenarios"

echo "1) the dinner peak planned twice with its own seed, in two processes a moment apart:"
sim plan -scenario "$dir/dinner-peak.json" >"$work/a.txt"
sleep 2
sim plan -scenario "$dir/dinner-peak.json" >"$work/b.txt"
head -1 "$work/a.txt" | sed 's/^/  /'
actions=$(($(wc -l <"$work/a.txt") - 1))
[[ "$actions" -ge 500 ]] || { echo "  only $actions planned actions: too few to be a dinner peak"; exit 1; }
echo "  $actions planned actions (couriers coming online, orders placed, orders accepted)"
cmp "$work/a.txt" "$work/b.txt" || { echo "  the same seed planned different actions"; exit 1; }
echo "  identical, line by line"

echo
echo "2) another seed plans other actions:"
sim plan -scenario "$dir/dinner-peak.json" -seed 4242 >"$work/c.txt"
head -1 "$work/c.txt" | sed 's/^/  /'
if cmp -s "$work/a.txt" "$work/c.txt"; then echo "  the same plan under another seed"; exit 1; fi
same=$(comm -12 <(tail -n +2 "$work/a.txt" | grep ' order_placed ' | sort) <(tail -n +2 "$work/c.txt" | grep ' order_placed ' | sort) | wc -l | tr -d ' ')
placed=$(grep -c ' order_placed ' "$work/a.txt")
echo "  of $placed orders, $same are placed identically in both plans"
[[ "$same" -lt $((placed / 20)) ]] || { echo "  the two plans are nearly the same"; exit 1; }

echo
echo "3) the plan does not depend on how fast the evening is played, nor on the clock:"
sim plan -scenario "$dir/dinner-peak.json" -speed 90 >"$work/d.txt"
cmp "$work/a.txt" "$work/d.txt" || { echo "  the plan changed with the speed"; exit 1; }
echo "  planned at 90x instead of 15x: identical"

echo
echo "4) a unit test asserts the same on the plan itself, not on its printout:"
go -C services/city-sim test -count=1 -run 'TestSameSeedSamePlan|TestDifferentSeedDifferentPlan|TestPlanDoesNotDependOnTheSpeed' ./internal/domain/
