#!/usr/bin/env python3
"""Send one labelled OTLP batch to the loopback-only dev verification stack."""
import argparse
import json
import secrets
import ssl
import time
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import HTTPSHandler, ProxyHandler, Request, build_opener


def attrs(values):
    return [
        {"key": key, "value": {"intValue": str(value)} if isinstance(value, int)
         else {"stringValue": value}}
        for key, value in values.items()
    ]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--port", type=int, default=14328)
    args = parser.parse_args()
    tls = ssl.create_default_context(cafile=str(args.state / "ca.crt"))
    client = build_opener(ProxyHandler({}), HTTPSHandler(context=tls))
    token = (args.state / "ingest/ingest.token").read_text().strip()
    now = time.time_ns() - 100_000_000
    trace_id = secrets.token_hex(16)
    parent_id = secrets.token_hex(8)
    spans = []

    def add(name, kind, duration_ms, fields, *, error=0, parent="", flags=0):
        current = {
            "traceId": trace_id, "spanId": parent_id if not spans else secrets.token_hex(8),
            "name": name, "kind": kind, "flags": flags,
            "startTimeUnixNano": str(now - duration_ms * 1_000_000),
            "endTimeUnixNano": str(now), "attributes": attrs(fields),
            "status": {"code": error},
        }
        if parent:
            current["parentSpanId"] = parent
        spans.append(current)

    add("GET /pilot/{id}", 2, 128, {"http.route": "/pilot/{id}", "http.request.method": "GET"})
    add("GET /pilot/{id}", 2, 6, {"http.route": "/pilot/{id}", "http.request.method": "GET",
                                    "http.response.status_code": 404}, parent=parent_id, flags=768)
    add("pilot.demo process", 5, 720, {"messaging.operation.type": "process"}, error=2)
    add("pilot.demo receive", 5, 8000, {"messaging.operation.type": "receive"})
    add("framework", 2, 4, {}, parent=parent_id, flags=256)
    add("database call", 3, 16, {}, parent=parent_id)
    group = {"resource": {"attributes": attrs({
        "service.name": "opscenter-apm-smoke", "service.namespace": "apm-verification",
        "service.instance.id": "opscenter-apm-smoke-1",
    })}, "scopeSpans": [{"scope": {"name": "opshub.verification"}, "spans": spans}]}

    def submit(groups, auth):
        body = json.dumps({"resourceSpans": groups}).encode()
        req = Request(f"https://127.0.0.1:{args.port}/v1/traces", data=body, headers={
            "Content-Type": "application/json", "Authorization": "Bearer " + auth,
        })
        with client.open(req, timeout=6) as response:
            return response.status

    try:
        submit([group], "invalid")
    except HTTPError as exc:
        if exc.code not in (401, 403):
            raise
    else:
        raise RuntimeError("receiver accepted invalid credentials")
    denied_id = secrets.token_hex(16)
    conflicting = {"resource": {"attributes": attrs({
        "service.name": "opscenter-apm-smoke", "k8s.namespace.name": "wrong-scope",
    })}, "scopeSpans": [{"spans": [dict(spans[0], traceId=denied_id)]}]}
    if submit([group, conflicting], token) != 200:
        raise RuntimeError("fixture export failed")
    print(json.dumps({"traceId": trace_id, "excludedTraceId": denied_id,
                      "phase": "isolated-fixture", "endUnixMs": now // 1_000_000,
                      "expectedCalls": 3, "expectedErrors": 2, "expectedTraceSpans": len(spans)}))


if __name__ == "__main__":
    main()
