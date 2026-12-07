# Trip Service

Сервис поездок для лабораторных по Go. Позволяет создать и завершить поездку,
сохранить координаты и посмотреть маршрут. Данные хранятся в PostgreSQL.
Если водитель долго не присылает координаты, сервис запрашивает их через Push Service.

## Запуск

Нужны Go 1.26+, Docker и релизный `tripgoctl` из курса.
Для `make generate` нужен `protoc` (`apt install protobuf-compiler` или
`brew install protobuf`); Go-плагины закреплены в `go.mod` и запускаются через `go tool`.
Для проверки кода также нужен `golangci-lint` v2 в `$(go env GOPATH)/bin`.

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
# Добавьте в .env отсутствующие настройки из .env.example (см. блок ЛР4 ниже).
make migrate
make run
```

Команды выполняются из корня репозитория. `tripgoctl` создаёт `.env` с настройками
окружения. Остальные переменные описаны в [.env.example](.env.example).
Файл `.env` в Git не добавляется.

По умолчанию сервис работает на `localhost:8080`:

```bash
curl -i localhost:8080/health
curl -i localhost:8080/ready
```

`/health` проверяет, что сервер работает, `/ready` — что доступна база.

HTTP-таймауты задаются через env: `HTTP_READ_TIMEOUT=10s`,
`HTTP_READ_HEADER_TIMEOUT=5s`, `HTTP_WRITE_TIMEOUT=10s`, `HTTP_IDLE_TIMEOUT=60s`.
Если переменная отсутствует, используется указанное значение по умолчанию;
нулевые, отрицательные и невалидные значения отклоняются при запуске.

Если `tripgoctl` выдаёт `embedded Push Service binary is absent`, нужна релизная
сборка со встроенной заглушкой пушей. При сборке из исходников `course-infra`
это цель `make build-tripgoctl-embedded`, а не обычный `go install`.

## API

| Метод | Путь | Действие |
|---|---|---|
| POST | `/api/v1/trips` | Создать поездку |
| GET | `/api/v1/trips/{tripId}` | Получить поездку |
| POST | `/api/v1/trips/{tripId}/finish` | Завершить поездку |
| POST | `/api/v1/trips/{tripId}/positions` | Сохранить координату |
| GET | `/api/v1/trips/{tripId}/positions` | Получить маршрут |

Форматы запросов и ответов — в [OpenAPI-контракте](contracts/openapi/trip-service.openapi.yaml).
Например, для активной поездки можно отправить точку и получить маршрут
(`TRIP_ID` — ID созданной поездки):

```bash
curl -i -X POST "localhost:8080/api/v1/trips/$TRIP_ID/positions" \
  -H 'Content-Type: application/json' \
  -d "{\"coordinates\":{\"latitude\":59.93,\"longitude\":30.33},\"recorded_at\":\"$(date -u +%FT%TZ)\"}"

curl -sS "localhost:8080/api/v1/trips/$TRIP_ID/positions"
```

Маршрут отсортирован по `recorded_at`, затем по `id`. Запоздавшие точки сохраняются,
но не уменьшают `last_position_at`: для этого используется `GREATEST` в SQL.
Точка и время последней координаты записываются в одной транзакции.
В завершённую поездку добавить координаты нельзя.

## Опрос устаревших поездок

Сканер → очередь → воркеры → Push Service.

Раз в 30 секунд сканер выбирает из БД активные поездки без свежих координат.
Если точек ещё не было, время считается от начала поездки. Найденные поездки
попадают в ограниченную очередь, откуда их забирают воркеры и отправляют
`REQUEST_POSITION` водителю.

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `POSITION_CHECK_INTERVAL` | `30s` | Интервал проверки |
| `POSITION_STALE_AFTER` | `60s` | Сколько ждать координату |
| `POSITION_WORKERS` | `4` | Количество воркеров |
| `POSITION_QUEUE_SIZE` | `100` | Максимальный размер очереди |
| `POSITION_SCAN_BATCH_SIZE` | `100` | Размер порции при чтении из БД |
| `PUSH_TRANSPORT` | `grpc` | Транспорт Push Service (`grpc` или резервный `http`) |
| `PUSH_GRPC_ADDR` | Из `.env` | gRPC-адрес Push Service |
| `PUSH_HTTP_URL` | Из `.env` | Нужен только при `PUSH_TRANSPORT=http` |
| `PUSH_REQUEST_TIMEOUT` | `1s` | Таймаут запроса координаты |
| `PUSH_REQUEST_INTERVAL` | `100ms` | Общая минимальная пауза между отправками воркеров |
| `SHUTDOWN_TIMEOUT` | `10s` в `.env` | Время на остановку сервиса |

Выборка читается порциями, без `OFFSET`, с продолжением по паре
`(COALESCE(last_position_at, started_at), id)`. Первый `dropped`, включая
вытеснение, останавливает обход; после полного батча сканер также останавливается,
если очередь заполнена. Следующий тик начинает обход заново.
В памяти находится только один батч, а не вся выборка.

Очередь приоритетная: сначала обрабатываются
поездки с самой старой координатой. Если очередь заполнена, более старая задача
вытесняет более свежую. Отброшенные задачи учитываются в `dropped` и пишутся
в лог с уровнем `Warn`. Сканер при этом не ждёт освобождения очереди.

Повторно поставить одну поездку не даёт map под mutex. Когда приходит координата,
ожидающая задача удаляется из очереди. Уже начавшийся запрос не отменяется.
Если устройство не ответило, поездка снова попадёт в выборку на следующем тике.
У воркера одна попытка отправки, без ретраев.

Отправки всех воркеров разделены общей паузой `PUSH_REQUEST_INTERVAL`
(по умолчанию — не более 10 запросов/с на экземпляр сервиса, без накопления
разрешений за время простоя). Ожидание отменяется при исчерпании бюджета shutdown;
`PUSH_REQUEST_TIMEOUT` начинает отсчитываться только после ожидания.

Паника при обработке задачи перехватывается через `recover`: в `Error`-лог
попадают ID поездки, ошибка и stack trace, а воркер продолжает обработку очереди.
Счётчик активных задач и дедупликация освобождаются и при панике.

Очередь реализована через min-heap и `sync.Cond` под общим mutex с map.
Добавление, извлечение и отмена занимают `O(log N)`. Только при переполнении
самая свежая ожидающая задача ищется за `O(N)`, где `N` ограничено
`POSITION_QUEUE_SIZE`; выполняющиеся задачи не вытесняются.

При остановке сначала завершаются HTTP- и gRPC-запросы, затем consumer, сканер и воркеры.
Воркеры разбирают остаток очереди в пределах `SHUTDOWN_TIMEOUT`, после чего
оставшиеся вызовы отменяются. Клиент Push Service и база закрываются последними.

Код опроса находится в `internal/worker/positions`, клиенты Push Service —
в `internal/gateway/push`. Для выборки поездок есть отдельный индекс.
Воспроизводимый `EXPLAIN (ANALYZE, BUFFERS)` для первой и последующих страниц —
в [плане SQL-запроса](docs/stale-trips-query-plan.md).

## ЛР4: gRPC и Kafka

### Настройки и генерация

`environment.toml` включает PostgreSQL, телеметрию, Push Service и Redpanda.
`tripgoctl connect` сообщает адрес Console и записывает адреса зависимостей в `.env`.
Помимо стандартных переменных курса добавьте в `.env`:

```dotenv
PUSH_TRANSPORT=grpc
BROKER_REQUEST_TIMEOUT=3s
CONSUMER_RECONNECT_INTERVAL=1s
CONSUMER_REBALANCE_TIMEOUT=5m
CONSUMER_PROCESS_TIMEOUT=5s
CONSUMER_WORKERS=4
CONSUMER_BATCH_SIZE=16
```

`GRPC_ADDR`, `PUSH_GRPC_ADDR`, `BROKER_BROKERS`, `TRIP_EVENTS_TOPIC`,
`TRIP_COMMANDS_TOPIC`, `TRIP_COMMANDS_DLQ_TOPIC`, `CONSUMER_GROUP` также обязательны
и описаны в `.env.example`. `BROKER_BROKERS` — адреса через запятую.
Невалидная конфигурация останавливает запуск. Бюджет rebalance должен превышать
`CONSUMER_BATCH_SIZE × (CONSUMER_PROCESS_TIMEOUT + 2 × BROKER_REQUEST_TIMEOUT)`.

```bash
make generate  # OpenAPI + protobuf обоих сервисов + gomock
make lint
make test
make test-integration
```

Оригинальный `push.proto` сохранён без изменений: локальный Go import path задаётся
флагами `Mpush/v1/push.proto=...` в Makefile. Контракт поездок — наш; номера и имена
черновых полей фильтрации `ListPositions` зарезервированы, а не переиспользованы.
Сгенерированные файлы находятся в `internal/generated/{trip,push}/v1`.

### gRPC API

Сервис `tripgo.trip.v1.TripService` слушает `GRPC_ADDR` (обычно `:9091`):

| Метод | Действие |
|---|---|
| `CreateTrip` | Создать поездку |
| `GetTrip` | Получить поездку |
| `FinishTrip` | Завершить поездку и попытаться опубликовать событие |
| `AddPosition` | Сохранить координату |
| `ListPositions` | Получить маршрут в том же порядке, что HTTP |

HTTP остаётся доступен. Транспорты вызывают одни usecase, proto-типы в домен и
usecase не передаются. Проверки UUID/наличия protobuf-сообщений находятся в
транспорте; общая проверка создания — `create.Input.Validate`, координат и времени —
в домене. Ошибки переводятся в одном месте: `internal/grpc/domainerror`.

| Ошибка | gRPC | HTTP |
|---|---|---|
| Валидация | `INVALID_ARGUMENT` | 400 |
| `ErrTripNotFound` | `NOT_FOUND` | 404 |
| `ErrTripCompleted` | `FAILED_PRECONDITION` | 409 |
| `ErrDriverBusy` | `ALREADY_EXISTS` | 409 |
| Прочее | `INTERNAL` | 500 |

Внутренние ошибки скрыты от клиента, но доступны в логах.
Включены recover, логирование, трассировка и метрики unary-вызовов, health check
`grpc.health.v1.Health` и reflection. При shutdown используется `GracefulStop`;
`Stop` — только принудительный fallback по истечении общего `SHUTDOWN_TIMEOUT`.

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"service":"tripgo.trip.v1.TripService"}' \
  localhost:9091 grpc.health.v1.Health/Check
grpcurl -plaintext -d '{"trip_id":"'"$TRIP_ID"'"}' \
  localhost:9091 tripgo.trip.v1.TripService/GetTrip
```

Push по умолчанию использует gRPC: одно соединение на весь процесс,
`context.WithTimeout(PUSH_REQUEST_TIMEOUT)` на каждый вызов. Коды `UNAVAILABLE`,
`DEADLINE_EXCEEDED`, `RESOURCE_EXHAUSTED` различаются в тексте ошибки воркера и
метке `rpc.grpc.status_code` клиентской метрики. Автоматические gRPC-ретраи отключены.
Старый HTTP-гейтвей сохранён как явно выбираемый fallback `PUSH_TRANSPORT=http`.
Интерфейс и весь код/тесты пула воркеров не изменены.

### Топики, inbox и DLQ

| Топик | Сообщение | Ключ | Кто пишет/читает |
|---|---|---|---|
| `trip.events.v1` | `TripCompletedEvent` | `trip_id` | Наш producer / внешние сервисы |
| `trip.commands.v1` | `CreateTripCommand` | `driver_id` | Console / наш consumer, группа `trip-service` |
| `trip.commands.v1.dlq` | Исходное необработанное сообщение | Исходный ключ | Наш consumer / ручной разбор |

Везде JSON; поля и примеры — [contracts/events/README.md](contracts/events/README.md).
Событие содержит новый UUID `event_id`, `event_type=trip.completed`, данные поездки
и UTC-времена. Заголовки: `event_type`, тот же `event_id`, `content-type=application/json`.
Топики создаёт окружение, не сервис.

Consumer валидирует обязательные поля, UUID, координаты, цену, `issued_at` и
совпадение ключа с `driver_id`; неизвестные JSON-поля игнорируются.
Ключ водителя даёт порядок команд одного водителя внутри партиции. Ключ поездки
сохраняет порядок событий одной поездки; случайный ключ этого не гарантирует,
а один общий ключ отправит всё в одну партицию и уберёт параллелизм.

Обработка:

1. `INSERT processed_commands ... ON CONFLICT DO NOTHING` внутри `TxManager`.
2. Если строка уже есть — `duplicate`, поездку не создаём.
3. Иначе в той же транзакции создаём поездку и историю, затем commit БД.
4. После успеха/дубля вручную коммитим Kafka offset. Автокоммит отключён.
5. Любая ошибка команды → DLQ → подтверждение публикации → commit offset.

FK `processed_commands.trip_id` — `DEFERRABLE INITIALLY DEFERRED`: inbox можно
вставить первым с уже сгенерированным ID поездки, а существование поездки проверится
при commit. Уникальный `command_id` защищает и от конкурентных дублей.
Ошибка создания откатывает inbox вместе с поездкой. Падение между commit БД и
commit offset приводит к повторной доставке, которая штатно даст `duplicate`.

Параллелизм ограничен `CONSUMER_WORKERS`; внутри партиции сообщения обрабатываются
последовательно с commit каждого. Блокировка rebalance действует только на
ограниченный батч. При shutdown новые сообщения не начинаются, текущие
дорабатываются и подтверждаются; по общему дедлайну их I/O отменяется.

DLQ сохраняет исходные key/value/headers, добавляя `dlq.reason`, `dlq.error`,
`dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`,
`dlq.occurred_at`. Успешная отправка логируется `Error`. Бизнес-ретраев нет:
в том числе временная ошибка БД уезжает в DLQ. Если недоступна сама DLQ или
не прошёл commit offset, offset **не** подтверждается: сессия переподключается,
возможна повторная доставка, но тихой потери сообщения нет.
Недоступность брокера не останавливает HTTP/gRPC.
DLQ нужно разбирать отдельно; после исправления причины сообщение можно
переотправить с исходным `command_id`, сохранив идемпотентность.

### Где может потеряться событие

Сначала завершается транзакция БД, затем `TripService.Finish` вызывает producer.
Если процесс упадёт между commit и publish либо публикация не удастся (брокер
недоступен, истёк таймаут, отменён запрос), поездка останется завершённой, а событие
может не попасть в Kafka. Ответ на успешно выполненный HTTP finish всё равно **200**.
Ошибка публикации — `Error`-лог и `tripgo.events.published{result="error"}`.
При таймауте подтверждения результат также неопределён: брокер мог принять событие.
Повторный finish не публикует событие заново, поскольку поездка уже завершена.
Атомарности между БД и Kafka здесь нет; её даст transactional outbox в ЛР5.

### Наблюдаемость и проверка вручную

Добавлены все метрики ЛР4: `rpc.server.duration`, `rpc.client.duration`,
`messaging.publish.duration`, `tripgo.events.published`, `tripgo.commands.consumed`,
`tripgo.consumer.lag`. Lag измеряется по committed offsets всей consumer-группы,
а не числом сообщений в локальном буфере.
W3C TraceContext передаётся через gRPC metadata и Kafka headers; спаны `publish`
и `consume` продолжают контекст, с `messaging.destination.name`.

В Console из `tripgoctl connect` выберите `trip.commands.v1` и отправьте пример
команды из контракта, указав key=`driver_id`:

1. Валидная команда → одна поездка в БД.
2. Та же команда с тем же `command_id` → второй поездки нет.
3. Битый JSON → сообщение в `trip.commands.v1.dlq`, следующие команды проходят.
4. Завершите поездку HTTP или gRPC → проверьте `trip.events.v1`.

Интеграционный тест под тегом `integration` проверяет реальный брокер → БД,
повтор команды, DLQ и HTTP finish → событие. Он создаёт и удаляет изолированные
тестовые топики/группу, не использует рабочую группу `trip-service`.
Отдельный интеграционный сценарий проверяет HTTP 200 и сохранённый статус
`completed` при недоступном брокере.
Отдельный тест БД проверяет конкурентные дубли и откат inbox при занятом водителе.
Unit-тесты проверяют коды всех методов, конвертацию, health/reflection/recover,
drain gRPC-запроса, push timeout, producer, consumer, порядок партиций и shutdown.

Изменения `internal/usecase` относятся **не к замене push**: добавлены общий
валидатор и транзакционный inbox для команд, а также общая проверка координаты.
Существующие тесты usecase и воркеров сохранены без изменений.
Server-streaming `WatchTripPositions` не реализован; сквозная трассировка реализована.

Для сдачи: ветка `homework/04`, PR в `main`; в описание PR приложите скриншот
реального DLQ-сообщения с заголовками из Console.

## Структура

- `cmd/trip-service` — запуск и сборка зависимостей.
- `internal/httpserver` — HTTP-обработчики.
- `internal/grpc/trip` — gRPC-обработчики.
- `internal/consumer/tripcommands` — обработка команд и DLQ.
- `internal/infra/kafka` — публикация, получение и commit, измерение lag.
- `internal/usecase` и `internal/domain` — логика работы с поездками.
- `internal/repository` и `internal/txmanager` — запросы к БД и транзакции.
- `internal/infra/telemetry` — логи, метрики и трейсы.
- `migrations` — миграции goose.

## Проверки

```bash
make test
make test-integration
make lint
go test -race -count=2 ./...
```

Для интеграционных тестов нужны запущенное окружение и применённые миграции.
Они создают свои поездки и удаляют их после проверки. Unit-тесты работают без БД.
В тестах пула тикер подменяется, гонки проверяются через `-race`, утечки горутин —
через `goleak`.
Отдельные тесты проверяют 250 поездок в трёх батчах по 100, одинаковые временные
метки на границе страниц, приоритет, вытеснение и конкурентную отмену.

`make generate` обновляет код из OpenAPI/protobuf и gomock-моки,
`make generate-mocks` — только моки.

Адреса Grafana и Jaeger выводит `tripgoctl connect`. Логи сервиса пишутся в JSON,
метрики и трейсы отправляются через OpenTelemetry.
Гистограмма `tripgo.stale_checks.rows_read` записывает число строк, прочитанных за тик
(в Prometheus — `tripgo_stale_checks_rows_read_*`). Переполнение и вытеснение
увеличивают и `tripgo.stale_checks{result=dropped}`, и
`tripgo.position_requests{result=dropped}`, но не длительность HTTP-вызовов.
Отмена ожидающей задачи по пришедшей координате увеличивает
`tripgo.position_requests{result=cancelled}`, но не попадает в длительность вызовов
Push Service. Уже начавшийся запрос учитывается по его результату: `success` или `error`.
Паники учитываются как `tripgo.position_requests{result=panic}` и в гистограмме
длительности с той же меткой. Отмена ожидания общей паузы учитывается как `cancelled`,
без записи в длительность HTTP-вызовов.
Gauge `tripgo.trips.active` при сборе метрик читает число активных поездок из БД,
поэтому корректен и после перезапуска сервиса.
