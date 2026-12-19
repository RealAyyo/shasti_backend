"""Проверка production Compose в отдельном локальном проекте с одноразовыми томами."""

import argparse
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import tempfile
import time
from urllib import error, request

ROOT = Path(__file__).resolve().parents[1]
SECRETS = ("POSTGRES_ADMIN_PASSWORD", "SHASTI_DB_PASSWORD", "PROD_CENTRIFUGO_API_KEY", "PROD_CENTRIFUGO_SECRET")


def require(ok, invariant):
    if not ok:
        raise RuntimeError(invariant)


def get(*args, **kwargs):
    return subprocess.check_output(args, text=True, **kwargs).strip()


def check_config(directory):
    env_file = directory / ".env.prod"
    init = ["sh", ROOT / "deploy/prod/env.sh"]
    subprocess.run(init, cwd=directory, check=True)
    data = env_file.read_bytes()
    subprocess.run(init, cwd=directory, check=True)
    require(data == env_file.read_bytes() and env_file.stat().st_mode & 0o777 == 0o600,
            "При повторном запуске секреты и права 0600 сохраняются")
    values = dict(line.split("=", 1) for line in data.decode().splitlines() if "=" in line and not line.startswith("#"))
    keys = [values[key] for key in SECRETS]
    require(len(set(keys)) == len(keys) and all(re.fullmatch("[a-f0-9]{64}", s) for s in keys),
            "Все четыре ключа независимы и содержат по 32 байта")

    project = "shasti_verify_" + secrets.token_hex(6)
    compose = ["docker", "compose", "-p", project, "--env-file", str(env_file), "-f", "compose.prod.yaml"]
    for key in SECRETS:
        result = subprocess.run(compose + ["config", "--quiet"], env={**os.environ, key: ""},
                                capture_output=True, text=True)
        require(result.returncode and key in result.stderr, f"Без {key} запуск запрещён")
    services = json.loads(get(*compose, "config", "--format", "json"))["services"]
    require(set(services) == {"api", "db", "centrifugo", "backup"}, "Состав production без тестовой почты")
    for name, spec in services.items():
        expected = {"api": [("127.0.0.1", 28080, 8080)], "centrifugo": [("127.0.0.1", 28000, 8000)]}
        ports = [(p.get("host_ip"), int(p["published"]), int(p["target"])) for p in spec.get("ports", [])]
        require(ports == expected.get(name, []), f"Только локальные порты API и WS, проверка {name}")
        require(spec["restart"] == "unless-stopped" and spec.get("healthcheck") and spec.get("logging"),
                f"Рестарт, проверка здоровья и ротация логов для {name}")
    api = services["api"]["environment"]
    require(api["CENTRIFUGO_URL"] == "http://centrifugo:9000/api", "Команды сервера идут через внутренний порт")
    require(api["TRUSTED_PROXY_CIDRS"] == values["PROD_NET_PREFIX"] + ".1/32", "Доверие только шлюзу хоста")
    require(api["SMTP_ALLOW_PLAINTEXT"] == "false" and not api["SMTP_ADDR"], "SMTP только с TLS и по выбору")
    require(all(values["POSTGRES_ADMIN_PASSWORD"] not in str(spec["environment"])
                for name, spec in services.items() if name != "db"), "Пароль администратора остаётся в БД")
    print("Секреты, порты и настройки Compose проверены", flush=True)
    return compose, values["SHASTI_DB_PASSWORD"]


def http(path, token=None, body=None, expected=200, port=28080, headers=None):
    req = request.Request(f"http://127.0.0.1:{port}{path}", headers=headers or {})
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if body is not None:
        req.add_header("Content-Type", "application/json")
        req.data = json.dumps(body).encode()
    try:
        response = request.urlopen(req, timeout=5)
    except error.HTTPError as exc:
        response = exc
    with response:
        require(response.status == expected, f"{path} вернул {response.status}, ожидался {expected}")
        return json.load(response) if expected in (200, 503) else None


def wait_healthy(dc):
    ids = get(*dc, "ps", "-aq").split()
    require(len(ids) == 4, "Есть четыре контейнера")
    for _ in range(90):
        info = json.loads(get("docker", "inspect", *ids))
        if all(c["State"]["Health"]["Status"] == "healthy" for c in info):
            limits = [c["HostConfig"]["Memory"] for c in info]
            require(min(limits) > 0 and sum(limits) <= 3072 * 2**20, "Оставлен запас памяти для ОС и nginx")
            require(all(c["HostConfig"]["CpusetCpus"] == "0,1" for c in info), "Стенд ограничен двумя CPU")
            require(all(not c["State"]["OOMKilled"] and not c["RestartCount"] for c in info),
                    "Нет аварийных перезапусков")
            return
        time.sleep(1)
    raise RuntimeError("Стек не вышел в healthy за 90 с")


def check_data(dc):
    db = dc + ["exec", "-T", "db"]

    def sql(query, name="shasti_load"):
        return get(*db, "psql", "-XAtq", "-v", "ON_ERROR_STOP=1", "-U", "shasti", "-d", name, "-c", query)

    require(sql("""SELECT NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
                   FROM pg_roles WHERE rolname=current_user""") == "t", "Роль приложения ограничена")
    require(sql("""SELECT current_setting('max_connections')::int -
                   current_setting('superuser_reserved_connections')::int >= 38
                   AND current_setting('fsync')='on' AND current_setting('synchronous_commit')='on'
                   AND current_setting('data_checksums')='on'""") == "t", "Пулы, запись на диск и контрольные суммы")
    http("/health", expected=204)
    for path in ("/api", "/api/info", "/health", "/metrics"):
        http(path, expected=404, port=28000)
    result = http("/v1/auth/request-code", body={"email": "test@example.invalid"}, expected=503)
    require(result == {"error": "email_unavailable"}, "Без SMTP почта недоступна")
    # Simulate the host nginx proxy on the published loopback interface.
    for i in range(11):
        http("/v1/auth/request-code", body={}, expected=400 if i < 10 else 429,
             headers={"X-Real-IP": "198.51.100.1"})
    http("/v1/auth/request-code", body={}, expected=400, headers={"X-Real-IP": "198.51.100.2"})
    a, b = [http("/v1/auth/guest", body={})["token"] for _ in range(2)]

    def action(token, kind, **params):
        return http("/v1/actions", token, {"id": secrets.token_hex(16), "type": kind, **params})

    room = action(a, "create_room")
    game = room["game_id"]
    action(b, "join_room", code=room["code"])
    for token in (a, b):
        action(token, "ready", game_id=game)
    snapshot = http("/v1/games/" + game, a)
    require(snapshot["status"] == "active", "Гости начали партию")
    subprocess.run(dc + ["stop"], check=True)
    subprocess.run(dc + ["up", "-d"], check=True)
    # Compose starts backup only after the API is healthy. Verify before
    # the 60-second turn clock expires, independently of backup scheduling.
    restored = http("/v1/games/" + game, a)
    require(restored["status"] == "active" and restored["state"] == snapshot["state"],
            "Перезапуск сохраняет активную партию и сессию")

    backup = dc + ["exec", "-T", "-u", "postgres", "backup"]
    dump = get(*backup, "sh", "/opt/shasti/backup.sh", "once")
    require(re.fullmatch(r"/backups/shasti-[0-9TZ.]+\.dump", dump), "Атомарная публикация архива")
    subprocess.run(db + ["createdb", "-U", "postgres", "-O", "shasti", "shasti_restore"], check=True)
    with subprocess.Popen(backup + ["cat", dump], stdout=subprocess.PIPE) as stream:
        subprocess.run(db + ["pg_restore", "-U", "shasti", "-d", "shasti_restore", "--no-owner",
                             "--no-acl", "--single-transaction", "--exit-on-error"], stdin=stream.stdout, check=True)
        require(stream.wait() == 0, "Архив полностью прочитан")
    query = """SELECT (SELECT count(*) FROM players), (SELECT count(*) FROM schema_versions),
               (SELECT count(*) FROM game_steps), id, version, position FROM games ORDER BY id"""
    require(sql(query) == sql(query, "shasti_restore"), "Копия восстанавливает игроков, версии и позиции")
    print("Гости, роли, рестарт, резервное копирование и восстановление проверены", flush=True)


def check_stack(directory, compose, password, games):
    endpoint = os.environ.get("DOCKER_HOST") or get("docker", "context", "inspect", "--format",
                                                    "{{.Endpoints.docker.Host}}")
    require(endpoint.startswith("unix://"), "Проверка запускается только с локальным Docker")
    overlay = directory / "limits.yaml"
    overlay.write_text("""services:
  db:
    cpuset: '0,1'
    networks: [fixtures]
    ports: ['127.0.0.1:25432:5432']
    environment:
      POSTGRES_DB: shasti_load
  api:
    cpuset: '0,1'
    environment:
      DATABASE_URL: postgres://shasti:${SHASTI_DB_PASSWORD}@db:5432/shasti_load?sslmode=disable
  centrifugo:
    cpuset: '0,1'
  backup:
    cpuset: '0,1'
    environment:
      PGDATABASE: shasti_load
networks:
  fixtures: {}
""")
    dc = compose + ["-f", str(overlay)]
    try:
        subprocess.run(dc + ["up", "--build", "-d"], check=True)
        wait_healthy(dc)
        check_data(dc)
        url = f"postgres://shasti:{password}@127.0.0.1:25432/shasti_load?sslmode=disable"
        subprocess.run(["go", "run", "./cmd/load", "-api-port", "28080", "-ws-port", "28000",
                        "-games", str(games), "-turns", "6"], check=True, env={**os.environ, "DATABASE_URL": url})
        wait_healthy(dc)
    finally:
        subprocess.run(dc + ["down", "-v", "--rmi", "local"], check=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--config-only", action="store_true")
    parser.add_argument("--games", type=int, default=3)
    args = parser.parse_args()
    os.chdir(ROOT)
    for variable in (*SECRETS, "PROD_SMTP_ADDR", "PROD_SMTP_FROM", "PROD_SMTP_USERNAME",
                     "PROD_SMTP_PASSWORD", "PROD_NET_PREFIX", "PROD_ALLOWED_ORIGINS", "COMPOSE_PROFILES"):
        os.environ.pop(variable, None)
    with tempfile.TemporaryDirectory() as tmp:
        directory = Path(tmp)
        compose, password = check_config(directory)
        if not args.config_only:
            check_stack(directory, compose, password, args.games)
