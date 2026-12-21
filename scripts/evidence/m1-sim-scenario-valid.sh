#!/usr/bin/env bash
# AC: scenarios live in services/city-sim/scenarios/ and declare city, seed, duration, scale, speed and demand curve; the dinner peak in one city at 1/20 scale is included and valid.
set -euo pipefail
export GOWORK=off
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
go -C services/city-sim build -o "$work/city-sim" ./cmd/city-sim
sim() { "$work/city-sim" "$@"; }
dir="$PWD/services/city-sim/scenarios"

echo "1) every scenario in services/city-sim/scenarios/ is valid, and plans orders:"
sim validate -dir "$dir" | tee "$work/valid.txt"
grep -q '^ok dinner-peak: madrid' "$work/valid.txt"

echo
echo "2) the dinner peak declares what the issue asks for:"
python3 - "$dir/dinner-peak.json" <<'EOF'
import json, sys
s = json.load(open(sys.argv[1]))
for k in ("city", "seed", "duration", "scale", "speed", "demand"):
    assert k in s, f"dinner-peak declares no {k}"
assert s["scale"] == 0.05, f"scale is {s['scale']}, want 1/20 = 0.05"
assert len(s["demand"]) >= 3, "the demand curve has no shape"
levels = [p["level"] for p in s["demand"]]
assert max(levels) == 1.0 and levels[0] < max(levels) and levels[-1] < max(levels), "the curve does not rise to a peak and fall"
c = s["checks"]
assert c["first_offer_share"] == 0.99 and c["first_offer_within"] == "30s", "the dispatch target is not declared"
print(f"  city {s['city']}, seed {s['seed']}, {s['duration']} simulated at {s['speed']}x, scale {s['scale']}, {len(s['demand'])} demand points")
print(f"  checks: {c['first_offer_share']:.0%} of first offers within {c['first_offer_within']}, at least {c['min_orders']} orders")
EOF

echo
echo "3) a scenario that is wrong is refused, and says why:"
refuse() { # <what is wrong> <expected words in the message> <sed expression>
  local name="$1" want="$2" expr="$3" f="$work/bad.json"
  sed "$expr" "$dir/dinner-peak.json" >"$f"
  if sim validate "$f" >"$work/out.txt" 2>&1; then echo "  accepted: $name"; cat "$work/out.txt"; exit 1; fi
  grep -qi "$want" "$work/out.txt" || { echo "  refused $name, but not for the right reason:"; cat "$work/out.txt"; exit 1; }
  echo "  refused: $name"
}
refuse "a misspelt setting" "unknown field" 's/"speed"/"sped"/'
refuse "an unknown city" "gotham" 's/"madrid"/"gotham"/'
refuse "no seed" "seed" '/"seed"/d'
refuse "a scale above the company's" "scale" 's/"scale": 0.05/"scale": 3/'
refuse "a demand curve that stops early" "demand ends" 's/"at": "2h30m"/"at": "2h"/'
refuse "a target that 20 orders cannot tell apart" "too few" 's/"min_orders": 150/"min_orders": 20/'
