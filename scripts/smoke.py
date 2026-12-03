#!/usr/bin/env python3
"""Проверка Gateway, PostgreSQL, Redis и сохранения данных после перезапуска."""
import argparse
import datetime
import json
from pathlib import Path
import subprocess
import time
import urllib.error
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[1]
BASE = ""


def request(method, path, body=None, status=200):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method,
                                 headers={"Content-Type": "application/json"})
    try:
        response = urllib.request.urlopen(req, timeout=6)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        result = json.load(response)
        assert response.status == status, (method, path, response.status, result)
        return result


def compose(*args):
    return subprocess.check_output(["docker", "compose", "exec", "-T", *args], cwd=ROOT, text=True).strip()


def main():
    global BASE
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument("--restart", action="store_true", help="проверить отказ и перезапустить сервисы тестового стенда")
    restart = args.parse_args().restart
    config = json.loads(subprocess.check_output(["docker", "compose", "config", "--format", "json"], cwd=ROOT))
    gateway_port = config["services"]["gateway"]["environment"]["GATEWAY_ADDR"].split(":")[-1]
    port = subprocess.check_output(["docker", "compose", "port", "gateway", gateway_port], cwd=ROOT, text=True).strip().split(":")[-1]
    BASE = f"http://127.0.0.1:{port}"
    request("GET", "/ready")
    category = "smoke-" + uuid.uuid4().hex
    year = 3000 + (uuid.uuid4().int % 5000)
    day = datetime.date(year, 6, 10).isoformat()
    older_day = datetime.date(year, 6, 1).isoformat()
    report_path = f"/api/reports/summary?from={older_day}&to={day}"
    key = f"report:summary:{older_day}:{day}"
    budgets_key = "budgets:all"
    request("POST", "/api/budgets", {"category": category, "limit": 500}, 201)
    request("POST", "/api/budgets", {"category": category, "limit": 600}, 201)
    first = request("POST", "/api/transactions", {"category": category, "amount": 125, "date": day}, 201)
    older = request("POST", "/api/transactions", {"category": category, "amount": 50, "date": older_day}, 201)
    assert older["id"] > first["id"] and older["amount"] == 50
    error = request("POST", "/api/transactions", {"category": category, "amount": 426, "date": day}, 409)
    assert error == {"error": "budget exceeded"}
    before = [tx for tx in request("GET", "/api/transactions") if tx["category"] == category]
    assert [tx["id"] for tx in before] == [first["id"], older["id"]]
    budget = [b for b in request("GET", "/api/budgets") if b["category"] == category]
    assert budget == [{"category": category, "limit": 600}]
    # Второй список приходит из Redis; запись бюджета удаляет ключ.
    assert [b for b in request("GET", "/api/budgets") if b["category"] == category] == budget
    sql = f"SELECT count(*), sum(amount) FROM expenses WHERE category='{category}'; SELECT count(*), max(limit_amount) FROM budgets WHERE category='{category}';"
    db_env = config["services"]["db"]["environment"]
    rows = compose("db", "psql", "-U", db_env["POSTGRES_USER"], "-d", db_env["POSTGRES_DB"], "-At", "-c", sql)
    assert rows.splitlines() == ["2|1.75", "1|6.00"], rows
    report = request("GET", report_path)
    assert report["categories"] == [{"category": category, "amount": 175}], report
    assert request("GET", report_path) == report
    redis_db = config["services"]["ledger"]["environment"]["REDIS_DB"]
    redis_args = ["redis", "redis-cli", "-n", redis_db]
    ttl = int(compose(*redis_args, "TTL", key))
    assert 0 < ttl <= 30, ttl
    assert json.loads(compose(*redis_args, "GET", key)) == report
    budgets_ttl = int(compose(*redis_args, "TTL", budgets_key))
    assert 0 < budgets_ttl <= 30, budgets_ttl
    assert category in compose(*redis_args, "GET", budgets_key)
    request("POST", "/api/budgets", {"category": category, "limit": 600}, 201)
    assert compose(*redis_args, "EXISTS", budgets_key) == "0"
    assert [b for b in request("GET", "/api/budgets") if b["category"] == category] == budget
    request("POST", "/api/transactions", {"category": category, "amount": 0}, 400)
    bulk = request("POST", "/api/transactions/bulk?workers=2", [
        {"category": category, "amount": 1, "date": day},
        {"category": category, "amount": 601, "date": day},
    ])
    assert bulk == {"accepted": 1, "rejected": 1, "errors": [{"index": 1, "error": "budget exceeded"}]}, bulk
    if restart:
        # Hold only this run's budget row until the HTTP deadline expires.
        cmd = ["docker", "compose", "exec", "-T", "db", "psql", "-XqAt",
               "-v", "ON_ERROR_STOP=1", "-U", db_env["POSTGRES_USER"], "-d", db_env["POSTGRES_DB"]]
        with subprocess.Popen(cmd, cwd=ROOT, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as lock:
            try:
                lock.stdin.write(f"BEGIN; SELECT category FROM budgets WHERE category='{category}' FOR UPDATE;\n")
                lock.stdin.flush()
                assert lock.stdout.readline().strip() == category
                timed_out = request("POST", "/api/transactions", {"category": category, "amount": 1}, 504)
                assert timed_out == {"error": "request timeout or canceled"}
            finally:
                lock.stdin.close()  # PostgreSQL rolls back the open transaction on disconnect.
        subprocess.run(["docker", "compose", "stop", "ledger"], cwd=ROOT, check=True)
        try:
            request("GET", "/ping")
            request("GET", "/ready", status=503)
            request("GET", "/api/transactions", status=500)
        finally:
            subprocess.run(["docker", "compose", "up", "-d", "--wait", "gateway"], cwd=ROOT, check=True)
        deadline = time.monotonic() + 30
        while True:
            try:
                request("GET", "/ready")
                break
            except (AssertionError, urllib.error.URLError):
                if time.monotonic() >= deadline:
                    raise
                time.sleep(0.25)
        after = [tx for tx in request("GET", "/api/transactions") if tx["category"] == category]
        assert len(after) == 3 and sum(tx["amount"] for tx in after) == 176, after
    print(f"PASS: HTTP → gRPC → PostgreSQL, Redis, bulk; category={category}")


if __name__ == "__main__":
    main()
