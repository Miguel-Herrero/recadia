#!/usr/bin/env python3
"""A stand-in for Grafana's datasource proxy, for the evidence of prediction-check.

    fake_grafana.py <port> <fixture.json>

The fixture maps a query to the values it returns, newest rule first:
    {"<query>": {"at": {"<unix time>": <number>}, "default": <number>, "series": <n>}}
A query not in the fixture, or with neither an "at" for that time nor a "default", returns no data.
"series": 2 returns two series. Answers in the format of the Prometheus and Loki query APIs.
"""
import json
import sys
import urllib.parse
from http.server import BaseHTTPRequestHandler, HTTPServer

fixture = {}


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        url = urllib.parse.urlparse(self.path)
        q = urllib.parse.parse_qs(url.query)
        rule = fixture.get(q.get("query", [""])[0])
        at = q.get("time", [""])[0]
        value = None
        if rule:
            value = rule.get("at", {}).get(at, rule.get("default"))
        result = []
        if value is not None:
            result = [{"metric": {"s": str(i)}, "value": [float(at), str(value)]} for i in range(rule.get("series", 1))]
        body = json.dumps({"status": "success", "data": {"resultType": "vector", "result": result}}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    with open(sys.argv[2]) as f:
        fixture.update(json.load(f))
    HTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
