# Ledger

Бюджеты и расходы хранятся в PostgreSQL. Отчёты за период и список бюджетов
кешируются в Redis на 30 секунд. Все данные принадлежат пользователю: Ledger
получает его идентификатор от Gateway в метаданных gRPC `x-user-id`.
Требуются Go 1.26+, Docker Compose и Goose.

## Подготовка БД

Команды выполняются из корня проекта:

```sh
docker compose up -d --wait db redis
export DATABASE_URL='postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable'
export REDIS_ADDR='localhost:6379'
export REDIS_DB=0
export REDIS_PASSWORD=''

go install github.com/pressly/goose/v3/cmd/goose@v3.24.3
export PATH="$(go env GOPATH)/bin:$PATH"
goose -dir ./ledger/migrations postgres "$DATABASE_URL" up
```

Compose создаёт БД `cashapp` и пользователя `postgres` с паролем `postgres`.
Данные PostgreSQL сохраняются в Docker-томе. При локальной установке БД
можно создать командой `createdb -h localhost -U postgres cashapp`.

| Миграция | Что делает |
| --- | --- |
| `00001_budgets.sql` | таблица `budgets` |
| `00002_expenses.sql` | таблица `expenses` и индекс по категории и дате |
| `00003_owners.sql` | колонка `user_id` в обеих таблицах, `UNIQUE NULLS NOT DISTINCT (user_id, category)` вместо `UNIQUE (category)`, индекс `(user_id, category, date)` |

Таблица пользователей принадлежит сервису Auth: её миграция лежит в
`auth/migrations`, а версии хранятся в отдельной таблице `auth_goose_db_version`,
поэтому две цепочки Goose не мешают друг другу в одной базе. В Compose их
применяют одноразовые контейнеры `migrate` и `auth-migrate`.

В каждом файле миграции есть секции `-- +goose Up` и `-- +goose Down`.
Откат `00003` не удаляет данные, но завершится ошибкой, если у разных
владельцев есть одинаковые категории. Откат `00002` удаляет таблицу расходов
вместе с данными:

```sh
goose -dir ./ledger/migrations postgres "$DATABASE_URL" down
# Применить снова:
goose -dir ./ledger/migrations postgres "$DATABASE_URL" up
```

Миграции нужно применять перед запуском приложения и после изменений схемы.
`docker compose down` сохраняет том, а `docker compose down -v` удаляет его.

## Настройки и запуск

`DATABASE_URL` имеет приоритет. Если она не задана, строка подключения
собирается из `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASS`, `DB_NAME`.
Значения по умолчанию: `localhost:5432`, `postgres/postgres`, `cashapp`,
`sslmode=disable`. Redis: `REDIS_ADDR=localhost:6379`, `REDIS_DB=0`,
`REDIS_PASSWORD` пустой. `REDIS_DB` должен быть неотрицательным целым числом.

После миграций запустите отдельный gRPC-сервер с теми же переменными:

```sh
cd ledger
go run ./cmd/server
```

При старте выполняется Ping PostgreSQL и Redis. Успешные подключения
выводятся в лог вместе с прочитанными `REDIS_ADDR` и `REDIS_DB` (пароль не
логируется); при ошибке приложение завершается до запуска gRPC.
Пул PostgreSQL: 10 открытых соединений, 5 простаивающих, lifetime 30 минут.

## Владельцы данных

Gateway берёт идентификатор пользователя из проверенного JWT и передаёт его
метаданными gRPC `x-user-id`. Перехватчик `OwnerInterceptor` отклоняет любой
финансовый вызов без положительного владельца (`Unauthenticated`); исключение —
`Ready`. Методы сервиса и репозиториев принимают `userID` явно, каждый SQL-запрос
фильтрует `user_id`, поэтому пользователи не видят и не изменяют чужие бюджеты,
расходы, отчёты и выгрузки. Одинаковые категории у разных пользователей имеют
независимые лимиты.

Записи, созданные до миграции `00003`, остаются в таблицах с `user_id IS NULL`
и через API не видны. Передать их аккаунту можно запросом
`UPDATE budgets SET user_id = <id> WHERE user_id IS NULL;` и аналогичным для
`expenses` (при конфликте категорий сначала решите, какой лимит оставить).

## Хранение и отчёты

`SetBudget` обновляет бюджет через UPSERT по паре (владелец, категория). При добавлении расхода
вызывается `Validate()`, затем проверяется сумма всех расходов категории.
Сервис проверяет лимит через доменные интерфейсы репозиториев.
Проверка и INSERT выполняются в SQL-транзакции. `SELECT ... FOR UPDATE`
блокирует строку бюджета, чтобы параллельные запросы не превысили лимит.
Для категории без бюджета расходы разрешены.

В API суммы указаны целыми копейками, в БД — рублями `NUMERIC(14,2)`:
`amount: 450` соответствует `4.50`. Преобразование выполняется без `float64`.
Пустая дата расхода означает сегодня в UTC, непустая — `YYYY-MM-DD`.
Расходы выводятся по `date DESC, id DESC`, бюджеты — по категории.

`GetReportSummary(ctx, userID, from, to)` считает суммы по категориям за
интервал, включая обе даты, и добавляет текущий лимит категории и процент
использования: `limit_percent = amount / limit × 100`, округление до сотых
half-up в целых сотых долях процента (`domain.LimitPercent`). Без лимита оба
поля `null`. Порядок категорий, общий итог и правила дат не изменились.
После новых расходов отчёт может отставать до 30 секунд (TTL кеша); изменение
лимита сразу сбрасывает отчёты владельца.

## CSV

`ImportCSV` разбирает файл стандартным `encoding/csv` целиком до записи.
Заголовок должен быть ровно `amount,category,description,date` (регистр и
пробелы вокруг имён не важны, UTF-8 BOM допускается), иначе — `ValidationError`
без обращения к БД. Синтаксическая ошибка CSV — тоже `ValidationError`. Записи с
неверной суммой или числом полей попадают в сводку сразу, остальные идут в
`ImportTransactions` — тот же пул воркеров, проверка лимита и SQL-транзакции,
что и у JSON bulk. Индексы ошибок пула переводятся обратно в номер записи и
строку файла. `ExportCSV` пишет тот же формат через `csv.Writer`, строки по
возрастанию даты и id.

## Кеш Redis

Оба кеша работают по схеме cache-aside внутри сервиса, Gateway о них не знает.

| Ключ | Метод | TTL | Когда сбрасывается |
| --- | --- | --- | --- |
| `report:summary:v2:user:<id>:<from>:<to>` | `GetReportSummary` | 30 с | по TTL; все отчёты владельца — после изменения лимита, добавления расхода или импорта с принятыми строками (`SCAN` + `DEL` по префиксу) |
| `budgets:user:<id>` | `ListBudgets` | 30 с | `DEL` после успешного `SetBudget` и по TTL |

Идентификатор владельца в ключе разделяет кеш пользователей. Метка `v2` в ключе
отчёта отделяет новый формат (с `limit` и `limit_percent`) от значений
`report:summary:<from>:<to>`, записанных предыдущей версией: старые ключи
никогда не читаются и истекают по TTL. По содержимому их отличить нельзя —
в старом JSON нет полей, и при разборе они стали бы `null`, то есть «нет лимита».

Чтение: ключ найден — значение разбирается и возвращается (`cache hit`);
не найден — данные читаются из PostgreSQL, записываются в Redis с TTL и
возвращаются (`cache miss`). Значения хранятся строкой JSON. Если Redis
недоступен или значение повреждено, метод читает PostgreSQL и пишет
`cache read failed` / `cache write failed`, запрос не падает.

`SetBudget` удаляет ключ бюджетов владельца только после успешной записи в БД, поэтому
невалидный бюджет или ошибка БД кеш не трогают. Если сам `DEL` не удался,
запись остаётся в силе, а устаревший список живёт не дольше TTL. Проверка
лимита при добавлении расхода читает бюджет напрямую из PostgreSQL
(`SELECT ... FOR UPDATE`), а не из кеша. Список расходов не кешируется.

Два вызова подряд: первый даёт `miss`, второй — `hit`. Пример лога Ledger
после `DEL` обоих ключей, двух `GET /api/budgets`, двух запросов отчёта,
`POST /api/budgets` и ещё одного `GET /api/budgets`:

```text
Ledger: connected to PostgreSQL (pool: open=10 idle=5)
Ledger: connected to Redis (addr=localhost:6379 db=0)
Ledger gRPC listening on [::]:50051
budgets cache miss key=budgets:user:1
budgets cache hit key=budgets:user:1
report cache miss key=report:summary:v2:user:1:2026-10-01:2026-10-31
report cache hit key=report:summary:v2:user:1:2026-10-01:2026-10-31
budgets cache invalidated key=budgets:user:1
report cache invalidated prefix=report:summary:v2:user:1:
budgets cache miss key=budgets:user:1
```

TTL и содержимое ключей (`redis-cli` внутри контейнера, из корня проекта):

```sh
docker compose exec redis redis-cli -n 0 TTL budgets:user:1                                 # 30
docker compose exec redis redis-cli -n 0 TTL report:summary:v2:user:1:2026-10-01:2026-10-31  # 30
docker compose exec redis redis-cli -n 0 GET report:summary:v2:user:1:2026-10-01:2026-10-31
# {"from":"2026-10-01","to":"2026-10-31","total":450,"categories":[{"category":"...","amount":450,"limit":1000,"limit_percent":45}]}
```

Без Gateway то же показывает `go run ./cmd/demo` из каталога `ledger`: он
дважды вызывает `ListBudgets` и `GetReportSummary` и печатает время вызовов
(`miss` порядка миллисекунд, `hit` — сотни микросекунд). Демо пишет данные
владельца `DEMO_USER_ID` (по умолчанию 1), поэтому для чистого запуска задайте
отдельные `DATABASE_URL` и `REDIS_DB`.

Примеры HTTP-запросов, включая два вызова отчёта и проверку сохранения после
перезапуска, находятся в [README Gateway](../gateway/README.md).
Тесты запускаются по инструкции в [корневом README](../README.md).

## Слои

Сущности и контракты находятся в `internal/domain`, бизнес-логика — в
`internal/service`, SQL — в `internal/repository/pg`. Redis скрыт за контрактами
`ReportCache` и `BudgetCache`, поэтому сервис не импортирует клиенты хранения.

Публичный пакет `ledger` открывает внешний интерфейс `Service` (все методы
принимают `userID`) и фабрику
`Open(ctx) (Service, func() error, error)`. Фабрика собирает зависимости через
конструкторы; при неудачном старте закрывает уже открытые ресурсы.
Возвращённая функция закрытия безопасна для повторного вызова.
Миграции при старте не запускаются.

Полная структура и пример подключения в Gateway — в [корневом README](../README.md).
