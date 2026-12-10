#!/usr/bin/env python3
"""Lancer une seule API Phase 8 avec RESERVATION_TTL=5s et PAYMENT_FAILURE_PERCENT=0."""
import argparse
import json
import time
import urllib.error
import urllib.request
import uuid
from datetime import datetime, timedelta, timezone

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--port", type=int, default=18083)
args = parser.parse_args()
base = f"http://127.0.0.1:{args.port}"
suffix = uuid.uuid4().hex[:12]
password = "TestDropZoneExpiration123!"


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
    email = f"phase8-{label}-{suffix}@example.com"
    request("POST", "/auth/register", 201, {"email": email, "password": password, "role": role})
    auth = request("POST", "/auth/login", 200, {"email": email, "password": password})
    token = auth.get("token") or auth.get("access_token")
    if not token:
        raise AssertionError("JWT introuvable")
    return token


def wait_status(path, token, wanted, intermediate, timeout=15):
    deadline = time.monotonic() + timeout
    while True:
        order = request("GET", path, 200, token=token)
        if order["status"] == wanted:
            return order
        if order["status"] != intermediate or time.monotonic() >= deadline:
            raise AssertionError(f"État attendu {wanted}: {order}")
        time.sleep(0.25)


seller = user("seller", "seller")
buyer = user("buyer", "buyer")
other = user("other", "buyer")
now = datetime.now(timezone.utc)
drop = request("POST", "/drops", 201, {"product": f"Test phase 8 {suffix}",
    "description": "Expiration automatique", "price_cents": 1000, "initial_stock": 1,
    "opens_at": (now - timedelta(minutes=5)).isoformat(),
    "closes_at": (now + timedelta(hours=1)).isoformat()}, seller)
drop_path = f"/drops/{drop['id']}"
order = request("POST", drop_path + "/orders", 201, token=buyer)
assert order["status"] == "reserved", order
path = f"/orders/{order['id']}"
assert request("GET", drop_path, 200)["available_stock"] == 0
request("POST", drop_path + "/orders", 409, token=other)
wait_status(path, buyer, "expired", "reserved")
assert request("GET", drop_path, 200)["available_stock"] == 1
request("POST", path + "/pay", 409, token=buyer)
request("POST", path + "/cancel", 409, token=buyer)
request("POST", drop_path + "/orders", 409, token=buyer)
assert request("GET", drop_path, 200)["available_stock"] == 1
new = request("POST", drop_path + "/orders", 201, token=other)
new_path = f"/orders/{new['id']}"
assert request("POST", new_path + "/pay", 202, token=other)["status"] == "payment_pending"
wait_status(new_path, other, "paid", "payment_pending")
stats = request("GET", drop_path + "/stats", 200, token=seller)
assert stats["paid"] == 1 and stats["reserved"] == 0 and stats["payment_pending"] == 0, stats
assert stats["remaining"] == 0 and stats["revenue_cents"] == 1000, stats
print("\nPHASE 8 HTTP VALIDÉE : expired, stock restitué, nouvelle commande paid, invariant respecté")
