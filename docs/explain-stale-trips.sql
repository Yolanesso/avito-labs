-- Запуск: psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f docs/explain-stale-trips.sql
-- Нужны применённые миграции. Постоянные таблицы и данные не изменяются.
\set ON_ERROR_STOP on
\pset pager off

BEGIN;
-- Временная trips скрывает public.trips только в этой сессии.
CREATE TEMP TABLE trips (
    LIKE public.trips INCLUDING DEFAULTS INCLUDING CONSTRAINTS
) ON COMMIT DROP;

-- Индекс из migrations/00004_stale_trips_index.sql.
CREATE INDEX trips_active_position_idx
    ON trips (COALESCE(last_position_at, started_at), id)
    INCLUDE (driver_id)
    WHERE status = 'active';

-- 100 000 поездок: 80 000 завершённых, 10 000 активных свежих,
-- 5 000 активных с устаревшей координатой и 5 000 активных без координат.
INSERT INTO trips (
    id, user_id, driver_id, start_latitude, start_longitude,
    end_latitude, end_longitude, price, status, started_at,
    finished_at, last_position_at
)
SELECT
    md5('trip-' || n)::uuid, md5('user-' || n)::uuid, md5('driver-' || n)::uuid,
    59.93, 30.33, 59.94, 30.34, 1000,
    CASE WHEN n % 5 = 0 THEN 'active' ELSE 'completed' END,
    now() - interval '2 days',
    CASE WHEN n % 5 = 0 THEN NULL ELSE now() END,
    CASE
        WHEN n % 4 = 0 THEN NULL
        WHEN n % 2 = 0 THEN now() - ((120 + n) * interval '1 second')
        ELSE now()
    END
FROM generate_series(1, 100000) AS series(n);

ANALYZE trips;

-- Обе формы запроса из TripRepository.FindStaleTrips.
PREPARE stale_first(double precision, integer) AS
SELECT id, driver_id, COALESCE(last_position_at, started_at)
FROM trips
WHERE status = 'active'
  AND COALESCE(last_position_at, started_at) < now() - ($1 * interval '1 second')
ORDER BY COALESCE(last_position_at, started_at), id
LIMIT $2;

PREPARE stale_next(double precision, integer, timestamptz, uuid) AS
SELECT id, driver_id, COALESCE(last_position_at, started_at)
FROM trips
WHERE status = 'active'
  AND COALESCE(last_position_at, started_at) < now() - ($1 * interval '1 second')
  AND (COALESCE(last_position_at, started_at), id) > ($3, $4)
ORDER BY COALESCE(last_position_at, started_at), id
LIMIT $2;

-- Курсор внутри группы поездок без координат, не начало выборки.
\echo 'Custom plan: first page'
SET LOCAL plan_cache_mode = force_custom_plan;
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE stale_first(60, 100);
\echo 'Custom plan: next page'
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE stale_next(60, 100, now() - interval '2 days', '80000000-0000-0000-0000-000000000000');

-- Проверяем, что параметризованный generic plan также использует range scan.
\echo 'Generic plan: first page'
SET LOCAL plan_cache_mode = force_generic_plan;
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE stale_first(60, 100);
\echo 'Generic plan: next page'
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE stale_next(60, 100, now() - interval '2 days', '80000000-0000-0000-0000-000000000000');

DEALLOCATE stale_first;
DEALLOCATE stale_next;
ROLLBACK;
