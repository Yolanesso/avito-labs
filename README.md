# Trip Service

Сервис поездок: создание и завершение, сохранение маршрута, запрос координат
через Push Service. HTTP и gRPC используют общие usecase; данные — в PostgreSQL,
команды и события — в Kafka.

## Запуск

Нужны Go 1.26+, Docker и релизный `tripgoctl` из курса.
Для генерации нужен `protoc`, для линтера — `golangci-lint` v2 в `$(go env GOPATH)/bin`.

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
# Дополните созданный .env настройками из .env.example.
make migrate
make run
```

Адреса БД, Push, брокера, Console, Grafana и Jaeger сообщает `tripgoctl connect`.
Все настройки описаны в [.env.example](.env.example); `.env` не коммитится.
Для ЛР4 дополнительно нужны:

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
`TRIP_COMMANDS_TOPIC`, `TRIP_COMMANDS_DLQ_TOPIC` и `CONSUMER_GROUP` обязательны.
Брокеры задаются через запятую. Бюджет rebalance должен превышать
`CONSUMER_BATCH_SIZE × (CONSUMER_PROCESS_TIMEOUT + 2 × BROKER_REQUEST_TIMEOUT)`.

## API

HTTP: `localhost:8080/api/v1`, gRPC: `localhost:9091`,
сервис `tripgo.trip.v1.TripService`.

| HTTP | gRPC | Действие |
|---|---|---|
| `POST /trips` | `CreateTrip` | Создать поездку |
| `GET /trips/{tripId}` | `GetTrip` | Получить поездку |
| `POST /trips/{tripId}/finish` | `FinishTrip` | Завершить поездку |
| `POST /trips/{tripId}/positions` | `AddPosition` | Сохранить координату |
| `GET /trips/{tripId}/positions` | `ListPositions` | Получить маршрут |

Контракты: [OpenAPI](contracts/openapi/trip-service.openapi.yaml),
[protobuf](contracts/proto/trip/v1/trip_service.proto).
`GET /health` проверяет работу сервера, `GET /ready` — доступность БД.
gRPC включает health check, reflection, recover, логи, метрики и трассировку.

| Ошибка | gRPC | HTTP |
|---|---|---|
| Валидация | `INVALID_ARGUMENT` | 400 |
| `ErrTripNotFound` | `NOT_FOUND` | 404 |
| `ErrTripCompleted` | `FAILED_PRECONDITION` | 409 |
| `ErrDriverBusy` | `ALREADY_EXISTS` | 409 |
| Прочее | `INTERNAL` | 500 |

Маппинг ошибок централизован в транспортных слоях, внутренние детали клиенту не выдаются.

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"trip_id":"'"$TRIP_ID"'"}' \
  localhost:9091 tripgo.trip.v1.TripService/GetTrip
```

## Kafka

| Топик | Сообщение | Ключ |
|---|---|---|
| `trip.events.v1` | `TripCompletedEvent` | `trip_id` |
| `trip.commands.v1` | `CreateTripCommand` | `driver_id` |
| `trip.commands.v1.dlq` | Необработанная команда | Исходный ключ |

Формат — JSON; [схемы и примеры](contracts/events/README.md).
Топики создаёт окружение. Заголовки события: `event_type=trip.completed`,
UUID `event_id` (тот же, что в теле), `content-type=application/json`.

Consumer группы `trip-service` валидирует команды, игнорируя неизвестные поля.
Партиции обрабатываются параллельно с ограничением `CONSUMER_WORKERS`,
внутри каждой — последовательно:

- Inbox `processed_commands`, поездка и история сохраняются одной транзакцией
  через `TxManager`. Повторный `command_id` даёт `duplicate` без второй поездки.
- Inbox вставляется через `ON CONFLICT DO NOTHING`; отложенный FK на поездку
  проверяется при commit. Ошибка создания откатывает и inbox.
- Offset коммитится вручную после успеха, дубля или подтверждённой отправки в DLQ.
  Падение между commit БД и offset приводит к безопасной повторной доставке.
- Любая ошибка обработки → DLQ, без бизнес-ретраев. Сохраняются key/value/headers,
  добавляются `dlq.reason`, `dlq.error`, `dlq.original_topic`,
  `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at`.
- Если отправка в DLQ или commit offset не удались, offset не подтверждается,
  сессия переподключается. HTTP/gRPC продолжают работать при недоступном брокере.

**Где теряется событие:** завершение поездки коммитится до публикации.
Падение процесса между этими шагами или ошибка publish могут оставить поездку
без события. HTTP всё равно возвращает `200`; ошибка — в `Error`-логе и
`tripgo.events.published{result="error"}`. При таймауте подтверждения брокер мог
принять событие. Повторный finish его не переотправляет; решение — outbox в ЛР5.

Для ручной проверки отправьте через Console валидную команду, её дубль и битый JSON:
ожидаются одна поездка и сообщение в DLQ. Затем завершите поездку и проверьте событие.
[Скриншот DLQ](docs/screenshots/homework-04-dlq.png).

## Push и остановка

Сканер ставит поездки без свежих координат в ограниченную приоритетную очередь.
Воркеры запрашивают координаты с общей паузой `PUSH_REQUEST_INTERVAL`;
при сохранении точки ожидающая задача отменяется.
[План SQL-запроса](docs/stale-trips-query-plan.md).

Push по умолчанию использует gRPC: одно соединение, таймаут `PUSH_REQUEST_TIMEOUT`,
без автоматических ретраев. Коды ошибок различаются в логах и метриках.
Резервный HTTP-гейтвей выбирается через `PUSH_TRANSPORT=http`.
Интерфейс и воркеры не изменены; изменения usecase относятся к inbox и общей валидации.

По `SIGINT`/`SIGTERM` сначала завершаются HTTP/gRPC-запросы (`GracefulStop`),
затем consumer и воркеры, после — клиенты и БД. Общий бюджет — `SHUTDOWN_TIMEOUT`.
Логи — JSON, метрики и трейсы — OpenTelemetry/OTLP.
W3C TraceContext передаётся через gRPC metadata и Kafka headers.

## Проверки

```bash
make generate          # OpenAPI, protobuf и gomock; Go-плагины закреплены в go.mod
make lint
make test              # unit-тесты с -race
make test-integration  # нужны окружение и миграции
go test -race -count=2 ./...
```

Интеграционные тесты проверяют брокер → БД, дубли, DLQ, событие при finish
и HTTP `200` при ошибке публикации. Тестовые поездки, топики и группа изолированы
и удаляются после проверки.
