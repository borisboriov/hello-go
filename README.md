# Система аналитики личных трат

Автор: Соскин Борис Яковлевич.

Gateway принимает HTTP-запросы и передаёт их процессу Ledger по gRPC. Ledger хранит бюджеты и расходы в PostgreSQL и кеширует отчёты и список бюджетов в Redis на 30 секунд. Для пакетного импорта Gateway передаёт массив одним RPC; число воркеров, проверку лимитов и сбор сводки обрабатывает Ledger.

## Запуск в Docker Compose

Нужны Docker с Compose v2.20+ и Make. Команды выполняются из корня репозитория.

```sh
cp .env.example .env
make migrate-up
make compose-up
curl -fsS http://localhost:8080/ping
curl -fsS http://localhost:8080/ready
curl -fsS http://localhost:8080/api/transactions
```

После подготовки `.env` достаточно одной команды `make compose-up`, в том числе с пустой базой. Compose дожидается PostgreSQL и успешного завершения одноразового контейнера Goose, затем запускает Ledger и Gateway. Отдельный `make migrate-up` удобен для пошаговой проверки и допускает повторный запуск. В логах Ledger виден порт gRPC, в логах Gateway — адрес проверенного соединения.

```sh
docker compose ps -a
make logs
make compose-down
```

`make logs` показывает поток логов Gateway, Ledger и PostgreSQL. `make compose-down` сохраняет том базы. Для отката одной миграции в запущенной тестовой БД используйте `make migrate-down`: откат миграции расходов удаляет таблицу вместе с её данными.

## Настройки

Compose читает `.env`; переменные оболочки имеют приоритет. Для запуска бинарей без Docker передайте значения в окружение процессов.

| Переменные | Назначение и значения по умолчанию |
| --- | --- |
| `DB_USER`, `DB_PASS`, `DB_NAME` | Пользователь, пароль и база для инициализации PostgreSQL: `postgres`, `postgres`, `cashapp`. Шаблон DSN находится в `.env.example`. |
| `DATABASE_URL` | DSN Ledger и Goose. В Compose хост `db:5432`, для бинаря на хосте — `localhost:5432`. Спецсимволы в пароле для DSN нужно URL-кодировать. |
| `POSTGRES_PORT`, `REDIS_PORT` | Порты БД и кеша на loopback хоста, по умолчанию 5432 и 6379. |
| `REDIS_ADDR`, `REDIS_DB` | В Compose `redis:6379`, база 0. При отдельном запуске Ledger подключается к `localhost:6379`; для внешнего Redis с паролем задайте `REDIS_PASSWORD`. |
| `LEDGER_PORT`, `LEDGER_ADDR` | Ledger слушает на `:50051`. Gateway использует `ledger:50051` в Compose или `localhost:50051` при локальном запуске. gRPC-порт доступен внутри сети Compose. |
| `GATEWAY_ADDR`, `GATEWAY_PORT` | Адрес HTTP при запуске бинаря (по умолчанию `:8080`). В Compose адрес формируется из `GATEWAY_PORT`. |
| `HTTP_BIND`, `HTTP_PORT` | Адрес и порт публикации Gateway, по умолчанию `0.0.0.0:8080`. Для доступа только с этого компьютера задайте `HTTP_BIND=127.0.0.1`. |
| `HTTP_READ_HEADER_TIMEOUT`, `HTTP_READ_TIMEOUT`, `HTTP_WRITE_TIMEOUT`, `HTTP_IDLE_TIMEOUT` | Время на чтение заголовков (5s), чтение запроса (10s), запись ответа (10s) и простой соединения (60s). |
| `REQUEST_TIMEOUT`, `STARTUP_TIMEOUT` | Дедлайн HTTP-запроса, передаваемый в gRPC (2s), и ожидание доступности Ledger при старте Gateway (30s). |
| `SHUTDOWN_TIMEOUT`, `STOP_GRACE_PERIOD` | Время на завершение активных запросов после SIGTERM (10s) и ожидание Docker перед принудительной остановкой (15s). |

## HTTP и gRPC

`GET /ping` проверяет HTTP-процесс. `GET /ready` вызывает Ledger и проверяет соединения с PostgreSQL и Redis. Готовый сервис отвечает 200, при недоступности зависимости — 503, при истечении общего дедлайна — 504.

| HTTP | Метод LedgerService |
| --- | --- |
| POST /api/transactions | AddTransaction |
| GET /api/transactions | ListTransactions |
| POST /api/budgets | SetBudget |
| GET /api/budgets | ListBudgets |
| GET /api/reports/summary | GetReportSummary |
| POST /api/transactions/bulk | ImportTransactions |

Суммы передаются целыми копейками. Ошибки InvalidArgument дают HTTP 400, FailedPrecondition и Aborted при превышении бюджета — 409, DeadlineExceeded и Canceled — 504, остальные ошибки бизнес-маршрутов — 500. Частичный отказ элементов пакета возвращает 200 со сводкой.

- [HTTP-контракты и примеры cURL](gateway/README.md)
- [Хранение, миграции и кеш Ledger](ledger/README.md)
- [Контракт Protobuf](proto/ledger/v1/ledger.proto)

## Сборка, генерация и тесты

Для локальной сборки и тестов нужен Go 1.26+. Сгенерированные файлы входят в репозиторий. После изменения контракта установите компилятор protoc и плагины, затем запустите генерацию в оба модуля:

```sh
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
make proto
make build
make test
```

Бинари находятся в `bin/ledger` и `bin/gateway`. Для проверки с БД и детектором гонок задайте параметры отдельной тестовой БД и Redis. Тесты создают собственные схемы и используют Redis DB 15. Без `TEST_DATABASE_URL` интеграционные тесты пропускаются.

```sh
TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/cashapp?sslmode=disable' \
TEST_REDIS_ADDR=127.0.0.1:6379 make test TEST_FLAGS='-race -count=1'
python3 scripts/smoke.py
```

Smoke-проверка использует работающий Compose-проект, записывает расходы в уникальную категорию и сверяет HTTP, строки PostgreSQL и ключи Redis. На отдельном проверочном стенде `python3 scripts/smoke.py --restart` также останавливает Ledger, проверяет ответы Gateway и восстановление доступа к данным.
