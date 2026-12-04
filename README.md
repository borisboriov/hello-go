# Система аналитики личных трат

Автор: Соскин Борис Яковлевич.

Микросервисное приложение для учёта расходов и бюджетов по категориям. Интерфейс
для локальной проверки — Swagger UI или cURL. В каталоге sheets лежит скрипт для Google Таблиц.

| Компонент | Роль |
| --- | --- |
| **Gateway** (`gateway/`) | HTTP API, проверка JWT, преобразование запросов в gRPC |
| **Auth** (`auth/`) | регистрация и вход по gRPC, bcrypt-хеши паролей в PostgreSQL, выдача JWT |
| **Ledger** (`ledger/`) | бизнес-логика по gRPC: расходы, лимиты, отчёты, bulk и CSV; PostgreSQL и кеш Redis |
| **Google Таблица** (`sheets/`) | Apps Script: отправка строки расхода и загрузка отчёта в лист |

```text
Swagger / curl ──localhost:8080──▶ Gateway ──gRPC──▶ Auth ───▶ PostgreSQL (users)
                                    │
                                    └──gRPC + x-user-id──▶ Ledger ──▶ PostgreSQL (budgets, expenses)
                                                              └────▶ Redis (кеш отчётов и бюджетов)
```

## Материалы

- [OpenAPI 3](gateway/docs/openapi.yaml) — все маршруты, JSON и CSV, коды ответов, схема Bearer.
  Работающий Gateway отдаёт тот же файл на `GET /openapi.yaml` и Swagger UI на `GET /docs`.
- [HTTP-контракты и примеры cURL](gateway/README.md)
- [Хранение, миграции и кеш Redis в Ledger](ledger/README.md), [демонстрация Redis](#демонстрация-redis)
- [Google Таблица: Apps Script и шаги подключения](sheets/README.md)
- Контракты gRPC: [ledger.proto](proto/ledger/v1/ledger.proto), [auth.proto](proto/auth/v1/auth.proto)

## Пример отчёта

За 1–4 декабря в тестовом аккаунте записали три расхода. Итоговый отчёт
показал **2 200 ₽** и долю использованного лимита по каждой категории.

| Категория | Потрачено | Лимит | Использовано |
| --- | ---: | ---: | ---: |
| Книги | 249,50 ₽ | — | — |
| Продукты | 1 500,50 ₽ | 5 000 ₽ | 30,01 % |
| Транспорт | 450 ₽ | 1 500 ₽ | 30 % |

Дополнительную покупку продуктов на 3 500 ₽ API отклонил с кодом `409`.
При повторном запросе Ledger вернул тот же отчёт из Redis.
[Данные сценария, ответ API и лог Redis](docs/report-example.md)

## Запуск с чистого клона

Нужны Docker с Compose v2.20+, Make и `openssl` (для генерации ключа).

```sh
git clone https://github.com/borisboriov/hello-go.git
cd hello-go
cp .env.example .env
# Ключ подписи JWT: случайное значение, в репозиторий не попадает (.env в .gitignore).
sed -i.bak "s/^JWT_SECRET=.*/JWT_SECRET=$(openssl rand -hex 32)/" .env && rm .env.bak
make compose-up
curl -fsS http://localhost:8080/ping    # {"message":"pong"}
curl -fsS http://localhost:8080/ready   # {"status":"ready"}
```

`make compose-up` работает и с пустой базой: Compose дожидается PostgreSQL,
применяет миграции Goose Ledger (`migrate`) и Auth (`auth-migrate`), затем
запускает Ledger, Auth и Gateway. Без `JWT_SECRET` Compose останавливается с
подсказкой. Если в `.env` уже есть старый проект без ключа, добавьте строку
`JWT_SECRET=` из `.env.example` и задайте значение.

```sh
docker compose ps -a
make logs           # Gateway, Ledger, Auth и PostgreSQL
make compose-down   # том базы сохраняется; docker compose down -v удаляет его
```

### Как проверить расход и отчёт

Откройте http://localhost:8080/docs или запустите из корня проекта:

```sh
python3 scripts/smoke.py
```

Скрипт регистрирует тестовых пользователей, записывает расходы и сверяет итог отчёта с PostgreSQL и Redis. В конце успешного прогона появится строка `PASS`. Для этого сценария нужны Python 3 и работающий локальный Compose.

### Первый запрос с токеном

```sh
curl -s -X POST http://localhost:8080/api/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"email":"student@example.com","password":"demo-password-1"}'
# {"id":1,"email":"student@example.com"}

TOKEN=$(curl -s -X POST http://localhost:8080/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"student@example.com","password":"demo-password-1"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["access_token"])')

curl -s http://localhost:8080/api/budgets -H "Authorization: Bearer $TOKEN"   # []
curl -s http://localhost:8080/api/budgets                                    # 401 {"error":"missing bearer token"}
```

Ответ входа: `{"access_token":"…","token_type":"Bearer","expires_in":43200,"expires_at":…}`.
Остальные примеры — в [README Gateway](gateway/README.md#проверка-через-curl).

## Модель доступа

- Регистрация открыта. `POST /api/auth/register`, `POST /api/auth/login`, `/ping`,
  `/ready`, `/openapi.yaml` и `/docs` доступны без токена.
- Все остальные пути `/api/` — бюджеты, расходы, отчёт, JSON bulk, импорт и
  экспорт CSV — требуют `Authorization: Bearer <JWT>`. Gateway проверяет подпись
  HS256 (другие алгоритмы отклоняются), издателя `cashapp-auth`, обязательный
  срок `exp` и числовой `sub`. Иначе — 401 с единым JSON ошибки.
- Каждый пользователь работает только со своими данными. Gateway передаёт
  идентификатор из проверенного токена в Ledger метаданными gRPC `x-user-id`;
  клиентские заголовки на владельца не влияют. Ledger отклоняет вызовы без
  владельца, все SQL-запросы фильтруют `user_id`, лимит уникален в паре
  (владелец, категория), ключи Redis содержат идентификатор владельца.
- Записи, созданные до появления авторизации, сохранены в БД с пустым
  `user_id` и через API не видны (см. [README Ledger](ledger/README.md#владельцы-данных)).
- Gateway доступен на localhost. Сервисы Auth и Ledger общаются внутри сети Docker.

## Настройки

Compose читает `.env`; переменные оболочки имеют приоритет. Для запуска бинарей
без Docker передайте значения в окружение процессов.

| Переменные | Назначение и значения по умолчанию |
| --- | --- |
| `JWT_SECRET` | Ключ HS256 для Auth и Gateway, не короче 32 байт. Значения по умолчанию нет. |
| `JWT_TTL` | Срок действия токена, `12h`. |
| `DB_USER`, `DB_PASS`, `DB_NAME` | Пользователь, пароль и база PostgreSQL: `postgres`, `postgres`, `cashapp`. |
| `DATABASE_URL` | DSN Ledger, Auth и миграций. В Compose хост `db:5432`, для бинаря на хосте — `localhost:5432`. |
| `POSTGRES_PORT`, `REDIS_PORT` | Порты БД и Redis на loopback хоста, 5432 и 6379. |
| `REDIS_ADDR`, `REDIS_DB`, `REDIS_PASSWORD` | Redis для Ledger: `redis:6379`, база 0, пароль не задан. |
| `LEDGER_PORT`, `LEDGER_ADDR` | gRPC Ledger: `:50051`; Gateway обращается к `ledger:50051`. |
| `AUTH_PORT`, `AUTH_ADDR` | gRPC Auth: `:50052`; Gateway обращается к `auth:50052`. |
| `GATEWAY_ADDR`, `GATEWAY_PORT` | Адрес HTTP внутри контейнера, `:8080`. |
| `HTTP_BIND`, `HTTP_PORT` | Адрес и порт Gateway на хосте. По умолчанию `127.0.0.1:8080`. |
| `HTTP_READ_HEADER_TIMEOUT`, `HTTP_READ_TIMEOUT`, `HTTP_WRITE_TIMEOUT`, `HTTP_IDLE_TIMEOUT` | Таймауты HTTP-сервера: 5s, 10s, 10s, 60s. |
| `REQUEST_TIMEOUT`, `STARTUP_TIMEOUT` | Дедлайн запроса, передаваемый в gRPC (2s), и ожидание Ledger и Auth при старте Gateway (30s). |
| `SHUTDOWN_TIMEOUT`, `STOP_GRACE_PERIOD` | Завершение активных запросов после SIGTERM (10s) и ожидание Docker (15s). |

## HTTP и gRPC

| HTTP | gRPC | Токен |
| --- | --- | --- |
| POST /api/auth/register | AuthService.Register | нет |
| POST /api/auth/login | AuthService.Login | нет |
| POST, GET /api/budgets | LedgerService.SetBudget, ListBudgets | да |
| POST, GET /api/transactions | LedgerService.AddTransaction, ListTransactions | да |
| POST /api/transactions/bulk | LedgerService.ImportTransactions | да |
| POST /api/transactions/import.csv | LedgerService.ImportTransactionsCSV | да |
| GET /api/transactions/export.csv | LedgerService.ExportTransactionsCSV | да |
| GET /api/reports/summary | LedgerService.GetReportSummary | да |
| GET /ready | LedgerService.Ready, AuthService.Ready | нет |

Суммы и лимиты — целые копейки, даты — `YYYY-MM-DD`. Ошибки — `{"error":"…"}`:
InvalidArgument → 400, Unauthenticated → 401, FailedPrecondition при превышении
лимита → 409, AlreadyExists при регистрации → 409, DeadlineExceeded и Canceled →
504, остальные ошибки → 500. Частичный отказ bulk и CSV возвращает 200 со сводкой.

Отчёт для каждой категории содержит `amount`, текущий `limit` и
`limit_percent` = расход за период / лимит × 100 (до сотых); без лимита оба поля
`null`. CSV: UTF-8, запятая, заголовок `amount,category,description,date`.

## Демонстрация Redis

Ledger подключается к Redis официальным клиентом `github.com/redis/go-redis/v9`
по `REDIS_ADDR`, `REDIS_DB` и необязательному `REDIS_PASSWORD`. При старте в логе:

```text
Ledger: connected to Redis (addr=redis:6379 db=0)
```

Ключи содержат владельца: `report:summary:v2:user:<id>:<from>:<to>` и
`budgets:user:<id>`, TTL 30 секунд. Процедура для пользователя с `id=1` и
токеном `$TOKEN` (см. [первый запрос](#первый-запрос-с-токеном)):

```sh
KEY='report:summary:v2:user:1:2026-12-01:2026-12-31'
docker compose exec redis redis-cli -n 0 DEL "$KEY"            # период без ключа
curl -s 'http://localhost:8080/api/reports/summary?from=2026-12-01&to=2026-12-31' -H "Authorization: Bearer $TOKEN"
curl -s 'http://localhost:8080/api/reports/summary?from=2026-12-01&to=2026-12-31' -H "Authorization: Bearer $TOKEN"
docker compose logs ledger | grep "$KEY"
docker compose exec redis redis-cli -n 0 GET "$KEY"            # тот же JSON, что и в HTTP-ответе
docker compose exec redis redis-cli -n 0 TTL "$KEY"            # 1..30
```

```text
report cache miss key=report:summary:v2:user:1:2026-12-01:2026-12-31
report cache hit key=report:summary:v2:user:1:2026-12-01:2026-12-31
```

Кеш бюджетов: два `GET /api/budgets` подряд дают `budgets cache miss`, затем
`budgets cache hit` по ключу `budgets:user:1`; `redis-cli GET budgets:user:1`
и `TTL budgets:user:1` показывают содержимое и срок до 30 секунд. Успешный
`POST /api/budgets` удаляет ключ бюджетов и отчёты владельца, поэтому следующий
список сразу возвращает новый лимит, а отчёт — пересчитанный процент.

## Google Таблица

Лист «Ввод» и лист «Отчёт», меню **Траты** с двумя действиями: отправить
выбранную строку расхода и загрузить отчёт за период. Суммы вводятся в рублях,
скрипт переводит их в копейки; отчёт показывает категории, суммы, лимиты,
проценты и итог. Apps Script выполняется на стороне Google и не может вызвать Gateway по localhost. Локальный прогон проверяет API, а работу в живой таблице нужно проверять отдельно.
Исходники и шаги подключения — в [sheets/README.md](sheets/README.md).

## Сборка, генерация и тесты

Для локальной сборки нужен Go 1.26+. Сгенерированные файлы входят в репозиторий.
После изменения контрактов установите `protoc` и плагины:

```sh
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
make proto   # ledger.proto → ledger и gateway, auth.proto → auth и gateway
make build   # bin/ledger, bin/auth, bin/gateway
```

Тесты: табличные тесты домена и сервисов, HTTP-тесты Gateway (в том числе 401
на каждом финансовом маршруте), интеграционные тесты с реальными PostgreSQL и
Redis. Без `TEST_DATABASE_URL` интеграционные тесты пропускаются; они создают
собственные схемы и используют Redis DB 15.

```sh
TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/cashapp?sslmode=disable' \
TEST_REDIS_ADDR=127.0.0.1:6379 \
make test TEST_FLAGS='-race -count=1 -coverprofile=cover.out'
make cover   # go tool cover -func по cover.out каждого модуля
python3 scripts/smoke.py
```

`scripts/smoke.py` работает с запущенным Compose-проектом: регистрирует два
аккаунта, проверяет 401 без токена, с чужой подписью и истёкшим сроком на всех
финансовых маршрутах, изоляцию данных, лимит и 409, отчёт с процентом, строки
PostgreSQL, ключи и TTL Redis, логи miss/hit, JSON bulk и CSV. На отдельном
проверочном стенде `python3 scripts/smoke.py --restart` дополнительно проверяет
504 по таймауту, остановку Ledger (200 на `/ping`, 503 на `/ready`, 500 на
финансовом маршруте) и восстановление после перезапуска. Для такого стенда
задайте свой проект и порты, например
`COMPOSE_PROJECT_NAME=cashapp-check HTTP_PORT=18080 POSTGRES_PORT=15432 REDIS_PORT=16379`.
