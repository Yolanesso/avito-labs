# План выборки устаревших поездок

Запросы соответствуют двум формам `TripRepository.FindStaleTrips`
из `internal/repository/positions.go`: первая страница без курсора и последующая
с условием `(COALESCE(last_position_at, started_at), id) > ($3, $4)`.

## Воспроизведение

После применения миграций:

```bash
psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f docs/explain-stale-trips.sql
```

`DATABASE_URL` должен быть экспортирован в окружение, как при запуске сервиса.
Скрипт создаёт **временную** таблицу `trips` со структурой колонок и ограничениями
из `public.trips`, а также индекс из миграции `00004`. Постоянные записи не меняются;
в конце выполняется `ROLLBACK`. Тестовый набор — 100 000 поездок:

- 80 000 завершённых;
- 10 000 активных со свежей координатой;
- 5 000 активных с устаревшей координатой;
- 5 000 активных без координат (`last_position_at IS NULL`).

Параметры: `staleAfter = 60s`, `limit = 100`. Курсор находится внутри группы
поездок без координат: время начала поездки и UUID `80000000-0000-0000-0000-000000000000`.
Перед измерениями выполняется `ANALYZE`. Принудительное отключение sequential scan
или сортировки не используется.

## Результат измерения

Получено 28 ноября 2026 года на PostgreSQL 16.10. Ниже — фактический вывод
`EXPLAIN (ANALYZE, BUFFERS)`; время выполнения зависит от окружения и прогрева
буферов. Для custom plan второй страницы конкретная дата курсора заменена
на `<cursor_time>`.

### Custom plan, первая страница

```text
Limit  (cost=0.29..129.90 rows=100 width=40) (actual time=0.032..0.581 rows=100 loops=1)
  Buffers: local hit=48 read=55 written=36
  ->  Index Scan using trips_active_position_idx on trips  (cost=0.29..8413.06 rows=6491 width=40) (actual time=0.030..0.569 rows=100 loops=1)
        Index Cond: (COALESCE(last_position_at, started_at) < (now() - '00:01:00'::interval))
        Buffers: local hit=48 read=55 written=36
Planning:
  Buffers: shared hit=41, local read=1
Planning Time: 0.545 ms
Execution Time: 0.641 ms
```

### Custom plan, последующая страница

```text
Limit  (cost=0.29..260.11 rows=100 width=40) (actual time=0.047..0.670 rows=100 loops=1)
  Buffers: local hit=43 read=59 written=45
  ->  Index Scan using trips_active_position_idx on trips  (cost=0.29..5622.67 rows=2164 width=40) (actual time=0.047..0.659 rows=100 loops=1)
        Index Cond: ((COALESCE(last_position_at, started_at) < (now() - '00:01:00'::interval)) AND (ROW(COALESCE(last_position_at, started_at), id) > ROW('<cursor_time>'::timestamp with time zone, '80000000-0000-0000-0000-000000000000'::uuid)))
        Buffers: local hit=43 read=59 written=45
Planning Time: 0.233 ms
Execution Time: 0.801 ms
```

### Generic plan, первая страница

```text
Limit  (cost=0.29..841.44 rows=649 width=40) (actual time=0.035..0.174 rows=100 loops=1)
  Buffers: local hit=103
  ->  Index Scan using trips_active_position_idx on trips  (cost=0.29..8413.07 rows=6491 width=40) (actual time=0.033..0.165 rows=100 loops=1)
        Index Cond: (COALESCE(last_position_at, started_at) < (now() - ($1 * '00:00:01'::interval)))
        Buffers: local hit=103
Planning Time: 0.097 ms
Execution Time: 0.202 ms
```

### Generic plan, последующая страница

```text
Limit  (cost=0.29..561.49 rows=216 width=40) (actual time=0.038..0.139 rows=100 loops=1)
  Buffers: local hit=102
  ->  Index Scan using trips_active_position_idx on trips  (cost=0.29..5622.67 rows=2164 width=40) (actual time=0.037..0.130 rows=100 loops=1)
        Index Cond: ((COALESCE(last_position_at, started_at) < (now() - ($1 * '00:00:01'::interval))) AND (ROW(COALESCE(last_position_at, started_at), id) > ROW($3, $4)))
        Buffers: local hit=102
Planning Time: 0.119 ms
Execution Time: 0.167 ms
```

## Выводы

- Все четыре плана используют частичный `trips_active_position_idx`. Условие
  `status = 'active'` обеспечено самим индексом; завершённые поездки в него не входят.
- Условие устаревания и граница курсора находятся в `Index Cond`, а не в `Filter`.
  Курсор ограничивает диапазон чтения индекса и в generic plan.
- Дополнительного `Sort` нет: порядок `(COALESCE(last_position_at, started_at), id)`
  соответствует порядку ключей индекса.
- `Limit` останавливает чтение после 100 строк; `OFFSET` не используется.
- Это `Index Scan`, не `Index Only Scan`: наличие `INCLUDE (driver_id)` само по себе
  не гарантирует выборку без обращений к таблице.
- Замеры выполнены на синтетических данных во временной таблице
  (`Buffers: local`), а не на production-нагрузке. При другой статистике или маленькой
  таблице PostgreSQL может обоснованно выбрать другой план.
