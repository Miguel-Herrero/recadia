"""Reads the analysis runs of one canary release and prints the record a person would read afterwards:
which version, at which step, which measurement, with what values. Exits 1 when the runs are not
what the caller expects.

Usage: kubectl get analysisrun -o json | python3 -I canary-record.py <expect> <pod template hash> <image> <step index>
  expect: promoted  every run Successful, one per gated step (two), every measurement present
          stopped   exactly one run, Failed, with the measurement that failed and its values
          no-traffic  exactly one run, not Successful, and canary-has-traffic never passed
"""
import json
import sys

METRICS = {"canary-has-traffic", "canary-error-rate-vs-stable", "canary-p95-latency-vs-stable"}

expect, new_hash, image, step = sys.argv[1:5]
items = json.load(sys.stdin)["items"]
runs = [
    i for i in items
    if any(a.get("name") == "canary-hash" and a.get("value") == new_hash for a in i["spec"].get("args", []))
]
problems = []


def describe(run):
    status = run.get("status", {})
    print(f"  analysis run {run['metadata']['name']}: {status.get('phase')}")
    for m in status.get("metricResults", []):
        values = [x.get("value") for x in m.get("measurements", [])]
        print(f"    {m['name']}: {m.get('phase')} (successful {m.get('successful', 0)}, failed {m.get('failed', 0)}, "
              f"errors {m.get('error', 0)}); measured {values}")
    if status.get("message"):
        print(f"    reason: {status['message']}")


print(f"record for version {image} (pod template {new_hash}):")
for r in runs:
    describe(r)

if expect == "promoted":
    if len(runs) != 2:
        problems.append(f"{len(runs)} analysis runs for this version, want 2 (one at 10% and one at 50%)")
    for r in runs:
        st = r.get("status", {})
        if st.get("phase") != "Successful":
            problems.append(f"{r['metadata']['name']} is {st.get('phase')}, not Successful")
        got = {m["name"] for m in st.get("metricResults", [])}
        if got != METRICS:
            problems.append(f"{r['metadata']['name']} measured {sorted(got)}, want {sorted(METRICS)}")
        for m in st.get("metricResults", []):
            if not m.get("measurements"):
                problems.append(f"{r['metadata']['name']}: {m['name']} has no measurement")
elif expect == "stopped":
    if len(runs) != 1:
        problems.append(f"{len(runs)} analysis runs for this version, want 1: it must stop at the first gated step")
    for r in runs:
        st = r.get("status", {})
        failed = [m for m in st.get("metricResults", []) if m.get("phase") == "Failed"]
        if st.get("phase") != "Failed" or not failed:
            problems.append(f"{r['metadata']['name']} is {st.get('phase')} with no failed measurement")
        for m in failed:
            vals = [x.get("value") for x in m.get("measurements", [])]
            print(f"  => stopped at step {step} of the rollout: {m['name']} failed; values {vals}")
elif expect == "no-traffic":
    # The canary was never called: the run must fail, and the traffic measurement must never pass.
    if len(runs) != 1:
        problems.append(f"{len(runs)} analysis runs for this version, want 1: it must stop at the first gated step")
    for r in runs:
        st = r.get("status", {})
        if st.get("phase") not in ("Failed", "Error", "Inconclusive"):
            problems.append(f"{r['metadata']['name']} is {st.get('phase')}: a canary nobody called was not stopped")
        traffic = [m for m in st.get("metricResults", []) if m["name"] == "canary-has-traffic"]
        if not traffic:
            problems.append(f"{r['metadata']['name']} has no canary-has-traffic result")
        for m in traffic:
            phases = [x.get("phase") for x in m.get("measurements", [])]
            values = [x.get("value") for x in m.get("measurements", [])]
            if m.get("successful", 0) or "Successful" in phases:
                problems.append(f"canary-has-traffic passed with no traffic: {values}")
            if m.get("phase") == "Successful" and m.get("failed", 0) == 0:
                problems.append("canary-has-traffic is Successful with no traffic")
            print(f"  => canary-has-traffic: {m.get('phase')}; measurements {phases}, values {values}")
else:
    problems.append(f"unknown expectation {expect}")

for p in problems:
    print(f"  PROBLEM: {p}", file=sys.stderr)
sys.exit(1 if problems else 0)
