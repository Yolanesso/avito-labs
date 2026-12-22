# Контракты событий

Оба топика — JSON. Время — RFC 3339 в UTC, деньги — целые рубли.
Неизвестные поля потребитель игнорирует; удалять и переименовывать поля нельзя.
Источник: https://github.com/course-go-autumn-2026/course/blob/main/homework/contracts/events/README.md

## `trip.events.v1` — `TripCompletedEvent`

Ключ — `trip_id`. Заголовки — `event_type`, `event_id`, `content-type: application/json`.
Публикуется при успешном переходе поездки в `completed`.

```json
{
  "event_id": "9f1d2c8e-4b3a-4c1f-8e2d-77c0b5a1e934",
  "event_type": "trip.completed",
  "trip_id": "1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111",
  "user_id": "5cb72c04-7650-45c9-a79b-bcdba0631e0c",
  "driver_id": "8860b315-ec86-42eb-a17c-7c163d721ff5",
  "price": 1450,
  "started_at": "2026-08-24T12:00:00Z",
  "finished_at": "2026-08-24T12:18:00Z",
  "occurred_at": "2026-08-24T12:18:00Z"
}
```

`event_id` — новый UUID на событие, одинаковый в теле и заголовке.
`occurred_at` — момент формирования события. Получатели могут дедуплицировать по `event_id`.

## `trip.commands.v1` — `CreateTripCommand`

Ключ — `driver_id`, заголовок — `content-type: application/json`.
Группа — `trip-service`, DLQ — `trip.commands.v1.dlq`.
Сообщение отправляется вручную через Redpanda Console.

```json
{
  "command_id": "3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73",
  "user_id": "5cb72c04-7650-45c9-a79b-bcdba0631e0c",
  "driver_id": "8860b315-ec86-42eb-a17c-7c163d721ff5",
  "start_point": { "latitude": 59.9398, "longitude": 30.3146 },
  "end_point": { "latitude": 59.9290, "longitude": 30.3626 },
  "price": 1450,
  "issued_at": "2026-08-24T12:00:00Z"
}
```

Все перечисленные поля обязательны. `command_id` — ключ идемпотентности.
Валидация бизнес-полей — как у HTTP API. Невалидные сообщения отправляются в DLQ.
