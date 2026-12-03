# Gateway

HTTP-шлюз проверяет JWT и передаёт запросы в Ledger и Auth по gRPC. Для запуска
всего стенда см. [корневой README](../README.md#запуск-с-чистого-клона). Локально,
при уже работающих Ledger и Auth:

```sh
cd gateway
JWT_SECRET="$(openssl rand -hex 32)" LEDGER_ADDR=localhost:50051 AUTH_ADDR=localhost:50052 go run .
```

`JWT_SECRET` должен совпадать с ключом Auth и быть не короче 32 байт, иначе
Gateway не запускается. HTTP-адрес берётся из `GATEWAY_ADDR` (по умолчанию
`:8080`). При старте Gateway проверяет готовность Ledger и Auth и передаёт
дедлайн каждого HTTP-запроса в gRPC. Полное описание API —
[openapi.yaml](docs/openapi.yaml), на работающем сервере — `GET /openapi.yaml`
и Swagger UI на `GET /docs`.

## Эндпоинты

| Метод | Путь | Токен | Ответ |
| --- | --- | --- | --- |
| POST | `/api/auth/register` | нет | 201 `{"id","email"}`; 400, 409 — email занят |
| POST | `/api/auth/login` | нет | 200 `{"access_token","token_type","expires_in","expires_at"}`; 401 |
| POST | `/api/budgets` | да | 201, создать или обновить лимит категории |
| GET | `/api/budgets` | да | 200, массив бюджетов пользователя |
| POST | `/api/transactions` | да | 201, расход с назначенным ID; 409 — превышен лимит |
| GET | `/api/transactions` | да | 200, массив расходов пользователя |
| POST | `/api/transactions/bulk?workers=2` | да | 200, сводка пакетного импорта JSON |
| POST | `/api/transactions/import.csv?workers=2` | да | 200, сводка импорта CSV; 400 — заголовок или синтаксис |
| GET | `/api/transactions/export.csv?from=…&to=…` | да | 200, `text/csv` |
| GET | `/api/reports/summary?from=…&to=…` | да | 200, отчёт с процентами лимитов |
| GET | `/ready` | нет | 200 или 503: Ledger, Auth, PostgreSQL, Redis |
| GET | `/ping` | нет | 200, `{"message":"pong"}` |
| GET | `/openapi.yaml`, `/docs` | нет | описание API и Swagger UI |

Суммы — положительные целые числа в копейках. Дата расхода необязательна:
по умолчанию сегодня в UTC, формат `YYYY-MM-DD`. Пустые списки — `[]`.
Ошибки — `{"error":"описание"}`: 400 — неверные данные, 401 — нет или неверный
токен, 409 — превышен лимит или email занят, 404 — неизвестный путь, 405 —
неподдерживаемый метод, 500 — внутренняя ошибка, 504 — таймаут или отмена.

## JWT

Middleware `RequireAuth` закрывает все пути `/api/`, кроме регистрации и входа.
Новый маршрут под `/api/` защищён по умолчанию. Токен принимается только в
заголовке `Authorization: Bearer <token>` и проверяется локально, без вызова Auth:

- алгоритм только HS256 (`none`, HS512, RS256 и другие отклоняются);
- подпись ключом `JWT_SECRET`;
- издатель `iss=cashapp-auth`;
- обязательный `exp` в будущем;
- `sub` — положительный идентификатор пользователя.

| Ситуация | Ответ 401 |
| --- | --- |
| нет заголовка или схема не Bearer | `{"error":"missing bearer token"}` |
| неверная подпись, алгоритм, издатель, нет `exp` | `{"error":"invalid token"}` |
| срок действия истёк | `{"error":"token expired"}` |

Идентификатор из `sub` передаётся в Ledger метаданными gRPC `x-user-id`.
Заголовки клиента его не подменяют; Ledger без владельца отвечает
Unauthenticated, а Gateway — 401.

## Проверка через cURL

```sh
BASE=http://localhost:8080
curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d '{"email":"student@example.com","password":"demo-password-1"}'
TOKEN=$(curl -s -X POST $BASE/api/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"student@example.com","password":"demo-password-1"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["access_token"])')
AUTH="Authorization: Bearer $TOKEN"

# 201; повторный запрос той же категории обновляет лимит (одна строка в БД).
curl -i -X POST $BASE/api/budgets -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"category":"food-demo","limit":10000}'

# 201; в expenses будет amount=30.00.
curl -i -X POST $BASE/api/transactions -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"amount":3000,"category":"food-demo","description":"обед","date":"2026-12-01"}'

# 409: 3000 + 8000 > 10000. Запись не добавляется.
curl -i -X POST $BASE/api/transactions -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"amount":8000,"category":"food-demo","date":"2026-12-01"}'

# 400: неверные данные.
curl -i -X POST $BASE/api/transactions -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"amount":0,"category":"food-demo"}'

curl -s $BASE/api/transactions -H "$AUTH"
curl -s $BASE/api/budgets -H "$AUTH"

# 3000 и 30 % от лимита.
curl -s "$BASE/api/reports/summary?from=2026-12-01&to=2026-12-31" -H "$AUTH"

# 401 без токена.
curl -i $BASE/api/transactions
```

Строки в PostgreSQL и сохранность после перезапуска (из корня проекта):

```sh
docker compose exec db psql -U postgres -d cashapp -c \
  "SELECT * FROM budgets WHERE category='food-demo'; SELECT * FROM expenses WHERE category='food-demo';"
docker compose restart ledger gateway
curl -s $BASE/api/transactions -H "$AUTH"
```

## Отчёт по категориям

`GET /api/reports/summary?from=YYYY-MM-DD&to=YYYY-MM-DD` возвращает расходы
пользователя по категориям за период включительно, в порядке имён категорий.

```json
{"from":"2026-12-01","to":"2026-12-31","total":4500,
 "categories":[{"category":"food-demo","amount":3000,"limit":10000,"limit_percent":30},
               {"category":"taxi","amount":1500,"limit":null,"limit_percent":null}]}
```

`limit` — текущий лимит категории в копейках, `limit_percent` — сумма за
период / лимит × 100, округлённая до сотых (half-up, расчёт в целых числах).
Без лимита оба поля `null`. `total` — сумма всех категорий в копейках.
400 — нет `from`/`to`, неверный формат или `from > to`.

Ledger считает суммы категорий в отдельных горутинах (`sync.WaitGroup`),
параллельно читает лимиты, пишет heartbeat `report: calculating...` раз в
400 мс и прекращает SQL по `ctx.Done()`. Результат кешируется в Redis на
30 секунд (см. [README Ledger](../ledger/README.md#кеш-redis)).

## Пакетный импорт JSON

`POST /api/transactions/bulk` принимает JSON-массив в формате одиночного
`POST /api/transactions`. `?workers=N` задаёт размер пула Ledger (по умолчанию 4,
не больше 32 и размера массива). Каждая транзакция проверяется и сохраняется
отдельно с учётом лимита. Ответ 200 содержит `accepted`, `rejected` и `errors`
с индексами входного массива начиная с нуля.

```sh
curl -s -X POST "$BASE/api/transactions/bulk?workers=2" -H "$AUTH" -H 'Content-Type: application/json' \
  -d '[{"amount":450,"category":"bulk-demo","description":"ланч"},
       {"amount":0,"category":"bulk-demo"},
       {"amount":600,"category":"food-demo"}]'
```

При неверном JSON или `workers` — 400. При отмене Ledger перестаёт выдавать
работу, дожидается воркеров и возвращает ошибку контекста; HTTP-ответ — 504,
уже сохранённые расходы остаются в базе. Пул проверяется тестами под `-race`.

## Импорт и экспорт CSV

Формат один для обоих направлений: UTF-8 (BOM допускается), разделитель —
запятая, первая строка — заголовок `amount,category,description,date`,
`amount` — целые копейки, `date` — `YYYY-MM-DD` (пустая — сегодня по UTC).
Поля с запятыми, кавычками и переводами строк заключаются в двойные кавычки,
кавычка внутри поля удваивается (RFC 4180). Gateway передаёт файл в Ledger
как есть; Ledger разбирает его стандартным `encoding/csv` и сохраняет записи
той же логикой, что и JSON bulk (лимиты, транзакции, пул воркеров).

```sh
cat > demo.csv <<'CSV'
amount,category,description,date
3000,csv-food,"обед, кафе ""Ромашка""",2026-12-01
abc,csv-food,ошибка суммы,2026-12-01
150,csv-taxi,"две
строки",2026-12-02
CSV
curl -s -X POST "$BASE/api/transactions/import.csv?workers=2" -H "$AUTH" \
  -H 'Content-Type: text/csv' --data-binary @demo.csv
# {"accepted":2,"rejected":1,"errors":[{"row":2,"line":3,"error":"amount must be an integer number of kopecks"}]}

curl -s "$BASE/api/transactions/export.csv?from=2026-12-01&to=2026-12-31" -H "$AUTH" -o export.csv
```

- Файл разбирается целиком до записи. Неверный заголовок или нарушенные
  кавычки — 400 и ни одной сохранённой строки.
- Ошибки отдельных записей не останавливают импорт: сводка 200 содержит `row`
  (номер записи данных с единицы) и `line` (строка файла, где запись
  начинается; многострочное поле занимает несколько строк) и причину: неверная
  сумма или дата, неверное число полей, `budget exceeded`.
- Тело запроса ограничено 1 MiB.
- Экспорт без параметров выгружает все расходы пользователя, иначе нужны оба
  параметра `from` и `to`. Строки идут по возрастанию даты и id. Ответ
  `text/csv; charset=utf-8` с `Content-Disposition: attachment`.

## Таймауты запросов

Middleware `Timeout` создаёт `context.WithTimeout` для каждого запроса
(`REQUEST_TIMEOUT`, по умолчанию 2s) и передаёт дедлайн в gRPC. При превышении
или отмене — 504 и `{"error":"request timeout or canceled"}`. Ответы
буферизуются, поэтому запрос с истёкшим дедлайном не может вернуть успех.

```sh
go test -race ./internal/api -run 'TestTimeoutMiddlewareReturns504|TestReviewDeadlineSuccessReturns504|TestSlowBodyDeadline|TestBodyKeepAlive' -v
```

Команды тестов и smoke-проверки — в [корневом README](../README.md#сборка-генерация-и-тесты).
