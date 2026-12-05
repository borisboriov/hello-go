#!/usr/bin/env python3
"""Сквозная проверка Gateway, Auth, Ledger, PostgreSQL и Redis на работающем Compose-проекте.

Скрипт регистрирует два аккаунта, проверяет JWT, изоляцию данных, лимиты,
отчёт с процентами, кеш Redis, JSON bulk и CSV. С --restart также проверяет
таймаут, остановку и восстановление Ledger. Флаг --redis-outage проверяет
запуск и работу без Redis. Проект и порты берутся из
окружения Docker Compose (COMPOSE_PROJECT_NAME, .env и переменные оболочки).
"""
import argparse
import base64
import datetime
import hashlib
import hmac
import json
from pathlib import Path
import subprocess
import time
import urllib.error
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[1]
BASE = ""
FINANCIAL_ROUTES = [
    ("GET", "/api/transactions"),
    ("POST", "/api/transactions"),
    ("GET", "/api/budgets"),
    ("POST", "/api/budgets"),
    ("GET", "/api/reports/summary?from=2026-01-01&to=2026-01-31"),
    ("POST", "/api/transactions/bulk"),
    ("POST", "/api/transactions/import.csv"),
    ("GET", "/api/transactions/export.csv"),
]


def call(method, path, body=None, token=None, content_type="application/json"):
    """Возвращает (status, headers, bytes) без проверки кода."""
    if body is None:
        data = None
    elif isinstance(body, (bytes, str)):
        data = body.encode() if isinstance(body, str) else body
    else:
        data = json.dumps(body).encode()
    headers = {"Content-Type": content_type}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data=data, method=method, headers=headers)
    try:
        response = urllib.request.urlopen(req, timeout=6)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        return response.status, response.headers, response.read()


def request(method, path, body=None, status=200, token=None, content_type="application/json"):
    code, headers, raw = call(method, path, body, token, content_type)
    result = json.loads(raw)
    assert code == status, (method, path, code, result)
    assert headers["Content-Type"] == "application/json; charset=utf-8", headers["Content-Type"]
    if status >= 400:
        assert list(result) == ["error"], result
    return result


def compose(*args):
    return subprocess.check_output(["docker", "compose", *args], cwd=ROOT, text=True).strip()


def b64(data):
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode()


def forge(secret, claims):
    """HS256-токен, подписанный заданным ключом, для проверки отказов."""
    header = b64(json.dumps({"alg": "HS256", "typ": "JWT"}).encode())
    payload = b64(json.dumps(claims).encode())
    signature = hmac.new(secret.encode(), f"{header}.{payload}".encode(), hashlib.sha256).digest()
    return f"{header}.{payload}.{b64(signature)}"


def wait_ready():
    deadline = time.monotonic() + 30
    while True:
        try:
            request("GET", "/ready")
            return
        except (AssertionError, urllib.error.URLError, ConnectionError):
            if time.monotonic() >= deadline:
                raise
            time.sleep(0.25)


def account(suffix):
    email = f"smoke-{suffix}-{uuid.uuid4().hex[:12]}@example.com"
    password = "smoke-" + uuid.uuid4().hex
    user = request("POST", "/api/auth/register", {"email": email, "password": password}, 201)
    request("POST", "/api/auth/register", {"email": email, "password": password}, 409)
    request("POST", "/api/auth/login", {"email": email, "password": password + "x"}, 401)
    login = request("POST", "/api/auth/login", {"email": email.upper(), "password": password})
    assert login["token_type"] == "Bearer" and login["expires_in"] > 0, login
    return user["id"], login["access_token"]


def cache_metrics():
    port = compose("port", "ledger", "9091").split(":")[-1]
    with urllib.request.urlopen(f"http://127.0.0.1:{port}/metrics", timeout=6) as response:
        return json.load(response)


def check_redis_outage(token, day, category):
    report_path = f"/api/reports/summary?from={day}&to={day}"
    before = cache_metrics()
    compose("stop", "redis")
    try:
        request("GET", "/ready")
        request("GET", "/api/budgets", token=token)
        request("GET", report_path, token=token)
        during = cache_metrics()
        assert during["budgets_error"] > before["budgets_error"], during
        assert during["report_error"] > before["report_error"], during

        compose("restart", "ledger")
        wait_ready()
        assert "warning: Redis unavailable at startup" in compose("logs", "--tail", "30", "ledger")
        request("POST", "/api/budgets", {"category": category, "limit": 500}, 201, token)
        request("POST", "/api/transactions", {"category": category, "amount": 100, "date": day}, 201, token)
        report = request("GET", report_path, token=token)
        assert [row for row in report["categories"] if row["category"] == category] == [
            {"category": category, "amount": 100, "limit": 500, "limit_percent": 20}
        ], report
    finally:
        compose("up", "-d", "--wait", "redis")

    assert request("GET", report_path, token=token) == report
    hits = cache_metrics()["report_hit"]
    assert request("GET", report_path, token=token) == report
    assert cache_metrics()["report_hit"] == hits + 1
    print("PASS: Ledger работает и запускается без Redis, кеш восстанавливается после запуска Redis")


def main():
    global BASE
    args = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    args.add_argument("--restart", action="store_true", help="проверить таймаут, отказ и перезапуск Ledger тестового стенда")
    args.add_argument("--redis-outage", action="store_true", help="остановить Redis и перезапустить Ledger на тестовом стенде")
    options = args.parse_args()
    config = json.loads(compose("config", "--format", "json"))
    gateway_env = config["services"]["gateway"]["environment"]
    gateway_port = gateway_env["GATEWAY_ADDR"].split(":")[-1]
    port = compose("port", "gateway", gateway_port).split(":")[-1]
    BASE = f"http://127.0.0.1:{port}"
    secret = gateway_env["JWT_SECRET"]
    db_env = config["services"]["db"]["environment"]
    redis_db = config["services"]["ledger"]["environment"]["REDIS_DB"]
    psql = ["exec", "-T", "db", "psql", "-U", db_env["POSTGRES_USER"], "-d", db_env["POSTGRES_DB"], "-At", "-c"]
    redis = ["exec", "-T", "redis", "redis-cli", "-n", redis_db]

    assert request("GET", "/ping") == {"message": "pong"}
    request("GET", "/ready")
    code, headers, _ = call("GET", "/openapi.yaml")
    assert code == 200 and headers["Content-Type"].startswith("application/yaml"), code

    # JWT: регистрация, вход и отказы на всех финансовых маршрутах.
    alice, token = account("a")
    bob, token_b = account("b")
    now = int(time.time())
    bad_tokens = {
        "missing bearer token": None,
        "invalid token": forge("wrong-" + secret, {"sub": str(alice), "iss": "cashapp-auth", "exp": now + 600}),
        "token expired": forge(secret, {"sub": str(alice), "iss": "cashapp-auth", "exp": now - 60}),
    }
    for method, path in FINANCIAL_ROUTES:
        for message, bad in bad_tokens.items():
            result = request(method, path, {} if method == "POST" else None, 401, token=bad)
            assert result == {"error": message}, (method, path, result)

    category = "smoke-" + uuid.uuid4().hex[:12]
    year = 3000 + (uuid.uuid4().int % 5000)
    day = datetime.date(year, 6, 10).isoformat()
    older_day = datetime.date(year, 6, 1).isoformat()
    report_path = f"/api/reports/summary?from={older_day}&to={day}"
    def versions():
        return tuple(map(int, compose(*psql, f"SELECT report_version, budgets_version "
                                          f"FROM ledger_cache_versions WHERE user_id={alice}").split("|")))


    # Лимит 10 000 коп., расход 3 000 → 30 %; 8 000 сверх лимита → 409 без записи.
    request("POST", "/api/budgets", {"category": category, "limit": 5000}, 201, token)
    request("POST", "/api/budgets", {"category": category, "limit": 10000}, 201, token)
    first = request("POST", "/api/transactions", {"category": category, "amount": 3000, "description": "обед", "date": day}, 201, token)
    error = request("POST", "/api/transactions", {"category": category, "amount": 8000, "date": day}, 409, token)
    assert error == {"error": "budget exceeded"}
    older = request("POST", "/api/transactions", {"category": category, "amount": 50, "date": older_day}, 201, token)
    assert older["id"] > first["id"] and older["amount"] == 50
    request("POST", "/api/transactions", {"category": category, "amount": 0}, 400, token)
    mine = [tx for tx in request("GET", "/api/transactions", token=token) if tx["category"] == category]
    assert [tx["id"] for tx in mine] == [first["id"], older["id"]], mine
    budget = [b for b in request("GET", "/api/budgets", token=token) if b["category"] == category]
    assert budget == [{"category": category, "limit": 10000}], budget

    sql = (f"SELECT count(*), sum(amount), min(user_id) FROM expenses WHERE category='{category}'; "
           f"SELECT count(*), max(limit_amount), min(user_id) FROM budgets WHERE category='{category}';")
    rows = compose(*psql, sql)
    assert rows.splitlines() == [f"2|30.50|{alice}", f"1|100.00|{alice}"], rows

    # Redis: miss, затем hit с тем же ключом; TTL 1–30 с, значение совпадает с HTTP.
    report_version, budgets_version = versions()
    report_key = f"report:summary:v3:user:{alice}:rev:{report_version}:{older_day}:{day}"
    budgets_key = f"budgets:v2:user:{alice}:rev:{budgets_version}"
    assert compose(*redis, "EXISTS", report_key) == "0"
    # Запас на расхождение часов хоста и Docker; ключ уникален для запуска.
    since = (datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(seconds=10)).strftime("%Y-%m-%dT%H:%M:%SZ")
    report = request("GET", report_path, token=token)
    assert report == {"from": older_day, "to": day, "total": 3050, "categories": [
        {"category": category, "amount": 3050, "limit": 10000, "limit_percent": 30.5}]}, report
    assert request("GET", report_path, token=token) == report
    ttl = int(compose(*redis, "TTL", report_key))
    assert 0 < ttl <= 30, ttl
    assert json.loads(compose(*redis, "GET", report_key)) == report
    logs = [line for line in compose("logs", "--no-log-prefix", "--since", since, "ledger").splitlines() if report_key in line]
    assert "report cache miss key=" + report_key in logs[0] and "report cache hit key=" + report_key in logs[1], logs

    request("GET", "/api/budgets", token=token)
    budgets_ttl = int(compose(*redis, "TTL", budgets_key))
    assert 0 < budgets_ttl <= 30, budgets_ttl
    assert category in compose(*redis, "GET", budgets_key)
    request("POST", "/api/budgets", {"category": category, "limit": 12000}, 201, token)
    assert versions() == (report_version + 1, budgets_version + 1)
    assert compose(*redis, "EXISTS", budgets_key, report_key) == "2"
    assert [b for b in request("GET", "/api/budgets", token=token) if b["category"] == category] == [{"category": category, "limit": 12000}]
    assert request("GET", report_path, token=token)["categories"][0]["limit_percent"] == 25.42

    # Изоляция: второй аккаунт не видит данные первого, лимит той же категории независим.
    assert [tx for tx in request("GET", "/api/transactions", token=token_b) if tx["category"] == category] == []
    assert request("GET", report_path, token=token_b) == {"from": older_day, "to": day, "total": 0, "categories": []}
    request("POST", "/api/budgets", {"category": category, "limit": 100}, 201, token_b)
    request("POST", "/api/transactions", {"category": category, "amount": 101, "date": day}, 409, token_b)
    assert [b for b in request("GET", "/api/budgets", token=token) if b["category"] == category][0]["limit"] == 12000

    # JSON bulk: workers=2, индексы ошибок соответствуют входному массиву.
    bulk = request("POST", "/api/transactions/bulk?workers=2", [
        {"category": category, "amount": 1, "date": day},
        {"category": category, "amount": 0, "date": day},
        {"category": category, "amount": 20000, "date": day},
    ], token=token)
    assert bulk == {"accepted": 1, "rejected": 2, "errors": [
        {"index": 1, "error": "transaction amount must be positive"},
        {"index": 2, "error": "budget exceeded"}]}, bulk

    assert request("GET", report_path, token=token)["total"] == 3051

    # CSV: кавычки и запятая в описании, ошибочная строка, превышение лимита.
    csv_day = datetime.date(year, 7, 1).isoformat()
    csv_report = f"/api/reports/summary?from={csv_day}&to={csv_day}"
    assert request("GET", csv_report, token=token)["total"] == 0
    csv_body = ("amount,category,description,date\n"
                f'500,{category},"кафе, ""Ромашка""",{csv_day}\n'
                f"abc,{category},ошибка суммы,{csv_day}\n"
                f"20000,{category},сверх лимита,{csv_day}\n"
                f"700,{category}-csv,без лимита,{csv_day}\n")
    imported = request("POST", "/api/transactions/import.csv?workers=2", csv_body, token=token, content_type="text/csv")
    assert imported == {"accepted": 2, "rejected": 2, "errors": [
        {"row": 2, "line": 3, "error": "amount must be an integer number of kopecks"},
        {"row": 3, "line": 4, "error": "budget exceeded"}]}, imported
    request("POST", "/api/transactions/import.csv", "sum,category\n1,a\n", 400, token, "text/csv")
    assert request("GET", csv_report, token=token)["total"] == 1200
    code, headers, raw = call("GET", f"/api/transactions/export.csv?from={csv_day}&to={csv_day}", token=token)
    assert code == 200 and headers["Content-Type"] == "text/csv; charset=utf-8", (code, headers)
    # Записи одного дня сортируются по id, а id назначают параллельные воркеры.
    lines = raw.decode().splitlines()
    assert lines[0] == "amount,category,description,date", lines
    assert sorted(lines[1:]) == sorted([f'500,{category},"кафе, ""Ромашка""",{csv_day}',
                                        f"700,{category}-csv,без лимита,{csv_day}"]), lines
    rows = compose(*psql, f"SELECT count(*), sum(amount) FROM expenses WHERE user_id={alice} AND date='{csv_day}'")
    assert rows == "2|12.00", rows

    metrics = cache_metrics()
    assert metrics["report_hit"] > 0 and metrics["report_miss"] > 0, metrics
    assert metrics["budgets_hit"] > 0 and metrics["budgets_miss"] > 0, metrics
    if options.restart:
        # Блокировка строки бюджета держит запрос до истечения REQUEST_TIMEOUT.
        cmd = ["docker", "compose", "exec", "-T", "db", "psql", "-XqAt", "-v", "ON_ERROR_STOP=1",
               "-U", db_env["POSTGRES_USER"], "-d", db_env["POSTGRES_DB"]]
        with subprocess.Popen(cmd, cwd=ROOT, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as lock:
            try:
                lock.stdin.write(f"BEGIN; SELECT category FROM budgets WHERE category='{category}' AND user_id={alice} FOR UPDATE;\n")
                lock.stdin.flush()
                assert lock.stdout.readline().strip() == category
                timed_out = request("POST", "/api/transactions", {"category": category, "amount": 1}, 504, token)
                assert timed_out == {"error": "request timeout or canceled"}
            finally:
                lock.stdin.close()  # PostgreSQL откатывает открытую транзакцию при отключении.
        subprocess.run(["docker", "compose", "stop", "ledger"], cwd=ROOT, check=True)
        try:
            request("GET", "/ping")
            request("GET", "/ready", status=503)
            request("GET", "/api/transactions", status=500, token=token)
            request("GET", "/api/transactions", status=401)
        finally:
            subprocess.run(["docker", "compose", "up", "-d", "--wait", "gateway"], cwd=ROOT, check=True)
        wait_ready()
        after = [tx for tx in request("GET", "/api/transactions", token=token) if tx["category"] == category]
        assert len(after) == 4 and sum(tx["amount"] for tx in after) == 3551, after
    if options.redis_outage:
        check_redis_outage(token, day, category + "-outage")
    print(f"PASS: JWT, HTTP → gRPC → PostgreSQL, Redis, bulk, CSV; users={alice},{bob} category={category}")


if __name__ == "__main__":
    main()
