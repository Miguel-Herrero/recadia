#!/usr/bin/env python3
"""Checks the post-deploy prediction of a merged pull request against Prometheus and Loki.

    prediction_check.py <pr-number>     read the PR, evaluate each prediction, comment the verdicts
    prediction_check.py --parse <file>  print the predictions found in a PR description (no network)

The form of a prediction is in docs/playbook/evidence.md#post-deploy-prediction. Each line is
one of held, broken, or could not be checked (with the reason); free text is never held.

Environment:
  GRAFANA_URL      Grafana of the environment (default http://127.0.0.1:3000), the one the observability
                   MCP server reads; Prometheus and Loki are reached through its datasource proxy
  GRAFANA_TOKEN    optional service-account token (a Viewer is enough)
  DEPLOYED_AT      RFC 3339 time the change reached the environment (default: when the PR was merged)
  PREDICTION_NOW   RFC 3339 "now", for tests (default: the clock)
  PREDICTION_DRY_RUN=1  print the comment instead of posting it
  GH               the gh binary (default gh)
"""
import datetime as dt
import json
import os
import re
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request

HELD, BROKEN, UNCHECKED = "held", "broken", "could not be checked"
MARKER = "<!-- prediction-check -->"
DATASOURCES = {"promql": ("prometheus", "api/v1/query"), "logql": ("loki", "loki/api/v1/query")}
WINDOW = re.compile(r"^(\d+)([smhd])$")
BOUND = re.compile(r"^(<=|>=|<|>|==)\s*(-?\d+(?:\.\d+)?)$")
DIRECTION = re.compile(r"^(down|up|unchanged)(?:\s+(\d+(?:\.\d+)?)%)?$")
LINE = re.compile(r"^(promql|logql):\s*(.+)$")
SECONDS = {"s": 1, "m": 60, "h": 3600, "d": 86400}
DEFAULT_TOLERANCE = 10.0


class Prediction:
    def __init__(self, raw, kind=None, query=None, expect=None, window=None, error=None):
        self.raw, self.kind, self.query, self.expect, self.window, self.error = raw, kind, query, expect, window, error


def section(body):
    """The text under '## Post-deploy prediction', without HTML comments."""
    body = re.sub(r"<!--.*?-->", "", body or "", flags=re.S)
    m = re.search(r"^##\s+Post-deploy prediction\s*$(.*?)(?=^##\s|\Z)", body, flags=re.S | re.M)
    return m.group(1) if m else None


def parse_line(raw):
    m = LINE.match(raw.strip())
    if not m:
        return Prediction(raw, error="line does not start with promql: or logql:")
    kind, rest = m.groups()
    parts = [p.strip() for p in rest.rsplit("|", 2)]  # a LogQL query has pipes of its own
    if len(parts) != 3 or not all(parts):
        return Prediction(raw, kind, error="expected '<query> | <expectation> | <window>'")
    query, expect, window = parts
    w = WINDOW.match(window)
    if not w:
        return Prediction(raw, kind, query, error=f"window '{window}' is not like 15m, 2h or 1d")
    seconds = int(w.group(1)) * SECONDS[w.group(2)]
    if seconds <= 0:
        return Prediction(raw, kind, query, error="window must be longer than zero")
    if not (BOUND.match(expect) or DIRECTION.match(expect)):
        return Prediction(raw, kind, query, error=f"expectation '{expect}' is not a bound (< 0.5) or up, down, unchanged")
    return Prediction(raw, kind, query.replace("$WINDOW", window), expect, seconds)


def parse(body):
    """Returns (predictions, free_text_lines, has_section, no_change)."""
    text = section(body)
    if text is None:
        return [], [], False, False
    preds, free = [], []
    fence, no_change = None, False  # fence: None outside, "prediction", or "other" (its content is free text)
    for line in text.splitlines():
        s = line.strip()
        if s.startswith("```"):
            fence = None if fence else ("prediction" if s[3:].strip() == "prediction" else "other")
            continue
        if not s:
            continue
        if fence == "prediction":
            preds.append(parse_line(s))
        elif fence == "other":
            free.append(s)
        elif re.match(r"^no runtime change\.?$", s, flags=re.I):
            no_change = True
        else:
            free.append(s)
    return preds, free, True, no_change


def parse_time(s):
    return dt.datetime.fromisoformat(s.replace("Z", "+00:00")).timestamp()


def instant(kind, query, at):
    """One number from an instant query, or raises ValueError saying why there is none."""
    uid, path = DATASOURCES[kind]
    base = os.environ.get("GRAFANA_URL", "http://127.0.0.1:3000").rstrip("/")
    url = f"{base}/api/datasources/proxy/uid/{uid}/{path}?" + urllib.parse.urlencode({"query": query, "time": f"{at:.0f}"})
    headers = {"Authorization": "Bearer " + os.environ["GRAFANA_TOKEN"]} if os.environ.get("GRAFANA_TOKEN") else {}
    try:
        with urllib.request.urlopen(urllib.request.Request(url, headers=headers), timeout=60) as r:
            data = json.loads(r.read().decode())
    except urllib.error.HTTPError as e:
        raise ValueError(f"{uid} answered HTTP {e.code}: {e.read().decode()[:160]}") from None
    except (urllib.error.URLError, OSError, json.JSONDecodeError) as e:
        raise ValueError(f"{uid} unreachable at {base}: {e}") from None
    if data.get("status") != "success":
        raise ValueError(f"{uid} refused the query: {str(data.get('error', data))[:160]}")
    result = data["data"]["result"]
    if data["data"].get("resultType") == "scalar":
        result = [{"value": result}]
    if not result:
        raise ValueError("the query returned no data")
    if len(result) > 1:
        raise ValueError(f"the query returned {len(result)} series; aggregate it to one with sum() or similar")
    value = float(result[0]["value"][1])
    if value != value:
        raise ValueError("the query returned NaN")
    return value


def fmt(v):
    return f"{v:.4g}"


def evaluate(p, deployed, now):
    """Returns (verdict, detail)."""
    if p.error:
        return UNCHECKED, p.error
    end = deployed + p.window
    if now < end:
        return UNCHECKED, f"the window has not ended yet (it ends {dt.datetime.fromtimestamp(end, dt.timezone.utc):%Y-%m-%d %H:%M}Z)"
    try:
        after = instant(p.kind, p.query, end)
        m = BOUND.match(p.expect)
        if m:
            op, limit = m.group(1), float(m.group(2))
            ok = {"<": after < limit, "<=": after <= limit, ">": after > limit, ">=": after >= limit, "==": after == limit}[op]
            return (HELD if ok else BROKEN), f"measured {fmt(after)}, expected {op} {fmt(limit)}"
        before = instant(p.kind, p.query, deployed)
    except ValueError as e:
        return UNCHECKED, str(e)
    word, tol = DIRECTION.match(p.expect).groups()
    detail = f"before {fmt(before)}, after {fmt(after)}"
    if word == "down":
        ok = after < before
    elif word == "up":
        ok = after > before
    else:
        t = float(tol or DEFAULT_TOLERANCE) / 100
        ok = abs(after - before) <= t * abs(before)
        detail += f", tolerance {fmt(t * 100)}%"
    return (HELD if ok else BROKEN), detail


def cell(s):
    return s.replace("|", "\\|").replace("\n", " ")


def comment(rows, notes):
    out = [MARKER, "## Post-deploy prediction check", ""]
    if rows:
        out += ["| Prediction | Verdict | Detail |", "|---|---|---|"]
        out += [f"| `{cell(r[0])}` | **{r[1]}** | {cell(r[2])} |" for r in rows]
        counts = {v: sum(1 for r in rows if r[1] == v) for v in (HELD, BROKEN, UNCHECKED)}
        out += ["", ", ".join(f"{n} {v}" for v, n in counts.items())]
    out += [""] + notes
    return "\n".join(out).rstrip() + "\n"


def build(body, deployed, now):
    preds, free, has_section, no_change = parse(body)
    rows = [(p.raw, *evaluate(p, deployed, now)) for p in preds]
    for f in free:
        rows.append((f, UNCHECKED, "free text cannot be checked by a program; write it as a promql: or logql: line"))
    notes = []
    if not rows:
        if no_change:
            notes.append("The pull request states no runtime change: there is nothing to check.")
        elif not has_section:
            rows.append(("(no Post-deploy prediction section)", UNCHECKED, "the description has no prediction"))
        else:
            rows.append(("(empty)", UNCHECKED, "the section states no prediction"))
    return comment(rows, notes)


def gh(*args, **kw):
    return subprocess.run([os.environ.get("GH", "gh"), *args], check=True, text=True, capture_output=True, **kw).stdout


def main(argv):
    if len(argv) == 3 and argv[1] == "--parse":
        with open(argv[2]) as f:
            preds, free, has_section, no_change = parse(f.read())
        for p in preds:
            print(f"error: {p.raw}: {p.error}" if p.error else f"{p.kind}\t{p.expect}\t{p.window}s\t{p.query}")
        for t in free:
            print(f"free-text: {t}")
        return 0
    if len(argv) != 2 or not argv[1].isdigit():
        print(__doc__, file=sys.stderr)
        return 2
    pr = argv[1]
    info = json.loads(gh("pr", "view", pr, "--json", "body,mergedAt,state"))
    if not info.get("mergedAt"):
        print(f"prediction-check: PR {pr} is not merged ({info.get('state')}); nothing was deployed", file=sys.stderr)
        return 1
    deployed = parse_time(os.environ.get("DEPLOYED_AT") or info["mergedAt"])
    now = parse_time(os.environ["PREDICTION_NOW"]) if os.environ.get("PREDICTION_NOW") else dt.datetime.now(dt.timezone.utc).timestamp()
    text = build(info["body"], deployed, now)
    if os.environ.get("PREDICTION_DRY_RUN") == "1":
        print(text)
        return 0
    gh("pr", "comment", pr, "--body", text)
    print(text)
    print(f"prediction-check: commented on PR {pr}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
