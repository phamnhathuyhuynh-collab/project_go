#!/usr/bin/env python3
"""Test local : lancer l'API avec PAYMENT_FAILURE_PERCENT=0 ou 100."""
import argparse
import json
import time
import urllib.error
import urllib.request
import uuid
from datetime import datetime, timedelta, timezone

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--port", type=int, default=18082)
parser.add_argument("--expected", choices=["paid", "payment_failed"], required=True)
args = parser.parse_args()
base = f"http://127.0.0.1:{args.port}"
suffix = uuid.uuid4().hex[:12]
password = "TestDropZonePayment123!"


def request(method, path, expected, body=None, token=None):
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(base + path, method=method, headers=headers,
                                 data=json.dumps(body).encode() if body is not None else None)
    try:
        with urllib.request.urlopen(req, timeout=15) as res:
            status, data = res.status, res.read()
    except urllib.error.HTTPError as exc:
        status, data = exc.code, exc.read()
    if status != expected:
        raise AssertionError(f"{method} {path}: {status}, attendu {expected}: {data.decode()}")
    print(f"PASS {method:5} {path:30} {status}")
    return json.loads(data) if data else None


def user(label, role):
    email = f"phase7-{label}-{suffix}@example.com"
    request("POST", "/auth/register", 201, {"email": email, "password": password, "role": role})
    auth = request("POST", "/auth/login", 200, {"email": email, "password": password})
    token = auth.get("token") or auth.get("access_token")
    if not token:
        raise AssertionError("JWT introuvable")
    return token


seller = user("seller", "seller")
buyer = user("buyer", "buyer")
other = user("other", "buyer")
now = datetime.now(timezone.utc)
drop = request("POST", "/drops", 201, {"product": f"Test phase 7 {suffix}",
    "description": "Paiement simulé", "price_cents": 1000, "initial_stock": 1,
    "opens_at": (now - timedelta(minutes=5)).isoformat(),
    "closes_at": (now + timedelta(hours=1)).isoformat()}, seller)
drop_path = f"/drops/{drop['id']}"
order = request("POST", drop_path + "/orders", 201, token=buyer)
path = f"/orders/{order['id']}"
request("POST", path + "/pay", 401)
request("POST", path + "/pay", 403, token=seller)
request("POST", path + "/pay", 403, token=other)
accepted = request("POST", path + "/pay", 202, token=buyer)
assert accepted["status"] == "payment_pending", accepted
request("POST", path + "/pay", 409, token=buyer)
request("POST", path + "/cancel", 409, token=buyer)
deadline = time.monotonic() + 30
while True:
    result = request("GET", path, 200, token=buyer)
    if result["status"] != "payment_pending":
        break
    if time.monotonic() >= deadline:
        raise AssertionError("Paiement non terminé en 30 s")
    time.sleep(0.25)
assert result["status"] == args.expected, result
paid = args.expected == "paid"
assert bool(result.get("paid_at")) == paid, result
stock = request("GET", drop_path, 200)
assert stock["available_stock"] == (0 if paid else 1), stock
stats = request("GET", drop_path + "/stats", 200, token=seller)
assert stats["paid"] == int(paid) and stats["remaining"] == (0 if paid else 1), stats
assert stats["payment_pending"] == 0 and stats["reserved"] == 0, stats
assert stats["revenue_cents"] == (1000 if paid else 0), stats
request("POST", path + "/pay", 409, token=buyer)
print(f"\nPHASE 7 HTTP VALIDÉE : {args.expected}, stock={stock['available_stock']}, revenu={stats['revenue_cents']}")
