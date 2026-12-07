//go:build integration

package tripcommands_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Yolanesso/avito-labs/internal/config"
	"github.com/Yolanesso/avito-labs/internal/consumer/tripcommands"
	"github.com/Yolanesso/avito-labs/internal/gateway/events"
	"github.com/Yolanesso/avito-labs/internal/httpserver"
	"github.com/Yolanesso/avito-labs/internal/infra/kafka"
	"github.com/Yolanesso/avito-labs/internal/infra/telemetry"
	"github.com/Yolanesso/avito-labs/internal/repository"
	"github.com/Yolanesso/avito-labs/internal/service"
	"github.com/Yolanesso/avito-labs/internal/txmanager"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

type results struct{ values chan string }

func (r results) Consumed(_ context.Context, result string) { r.values <- result }

func TestRealBrokerCommandInboxDLQAndEvent(t *testing.T) {
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, cfg.Database.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	suffix := uuid.NewString()
	cfg.Broker.Group = "trip-service-test-" + suffix
	cfg.Broker.CommandsTopic = "trip.commands.test." + suffix
	cfg.Broker.EventsTopic = "trip.events.test." + suffix
	cfg.Broker.DLQTopic = "trip.dlq.test." + suffix
	adminClient, err := kgo.NewClient(kgo.SeedBrokers(cfg.Broker.Brokers...))
	if err != nil {
		t.Fatal(err)
	}
	defer adminClient.Close()
	admin := kadm.NewClient(adminClient)
	topics := []string{cfg.Broker.CommandsTopic, cfg.Broker.EventsTopic, cfg.Broker.DLQTopic}
	responses, err := admin.CreateTopics(ctx, 2, 1, nil, topics...)
	if err != nil {
		t.Fatal(err)
	}
	for _, response := range responses {
		if response.Err != nil {
			t.Fatal(response.Err)
		}
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if _, err := admin.DeleteTopics(cleanup, topics...); err != nil {
			t.Error(err)
		}
		if _, err := admin.DeleteGroups(cleanup, cfg.Broker.Group); err != nil {
			t.Error(err)
		}
	}()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	metrics, err := telemetry.NewEventMetrics()
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := kafka.NewPublisher(cfg.Broker, metrics)
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	repo, tx := repository.NewTripRepository(pool, cfg.Database.QueryTimeout), txmanager.New(pool)
	received := results{values: make(chan string, 8)}
	handler := tripcommands.New(create.New(repo, tx, nil), repo, publisher, received, logger, cfg.Broker.DLQTopic, cfg.Broker.ProcessTimeout)
	consumer := kafka.NewConsumer(cfg.Broker, handler, logger)
	consumer.Start(ctx)
	defer func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := consumer.Shutdown(stopCtx); err != nil {
			t.Error(err)
		}
	}()
	user, driver, commandID := uuid.New(), uuid.New(), uuid.New()
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, "DELETE FROM trips WHERE user_id = $1", user); err != nil {
			t.Error(err)
		}
	}()
	body, err := json.Marshal(map[string]any{
		"command_id": commandID, "user_id": user, "driver_id": driver, "price": 1450,
		"start_point":  map[string]float64{"latitude": 59.9, "longitude": 30.3},
		"end_point":    map[string]float64{"latitude": 59.8, "longitude": 30.4},
		"issued_at":    time.Now().UTC(),
		"future_field": "unknown fields are ignored",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range [][]byte{body, body, []byte("{broken")} {
		if err := publisher.Publish(ctx, &kgo.Record{
			Topic: cfg.Broker.CommandsTopic, Key: []byte(driver.String()), Value: value,
			Headers: []kgo.RecordHeader{{Key: "content-type", Value: []byte("application/json")}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"ok", "duplicate", "dlq"} {
		select {
		case got := <-received.values:
			if got != want {
				t.Fatalf("consume result = %s, want %s", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE user_id = $1", user).Scan(&count); err != nil || count != 1 {
		t.Fatalf("trip count = %d, %v", count, err)
	}
	var tripID uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT trip_id FROM processed_commands WHERE command_id = $1", commandID).Scan(&tripID); err != nil {
		t.Fatal(err)
	}
	svc := service.NewTripService(repo, tx)
	svc.SetEvents(events.New(publisher, metrics, logger, cfg.Broker.EventsTopic))
	httpHandler := httpserver.NewHandler(pool.Ping, cfg.Database.QueryTimeout, svc)
	response := httptest.NewRecorder()
	httpHandler.FinishTrip(response, httptest.NewRequest(http.MethodPost, "/api/v1/trips/"+tripID.String()+"/finish", nil), tripID)
	if response.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", response.Code, response.Body.String())
	}
	verifyPublishedRecords(t, ctx, cfg.Broker, tripID)
}

func verifyPublishedRecords(t *testing.T, ctx context.Context, cfg config.BrokerConfig, tripID uuid.UUID) {
	t.Helper()
	reader, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...),
		kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{
			cfg.EventsTopic: {0: kgo.NewOffset().AtStart(), 1: kgo.NewOffset().AtStart()},
			cfg.DLQTopic:    {0: kgo.NewOffset().AtStart(), 1: kgo.NewOffset().AtStart()},
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	seen := map[string]bool{}
	for len(seen) < 2 {
		fetches := reader.PollRecords(ctx, 2)
		if err := fetches.Err(); err != nil {
			t.Fatal(err)
		}
		fetches.EachRecord(func(r *kgo.Record) {
			headers := kafka.HeaderCarrier{Record: r}
			seen[r.Topic] = true
			switch r.Topic {
			case cfg.DLQTopic:
				if string(r.Value) != "{broken" || headers.Get("dlq.original_topic") != cfg.CommandsTopic {
					t.Fatalf("bad DLQ record: %+v", r)
				}
			case cfg.EventsTopic:
				var event events.CompletedEvent
				if err := json.Unmarshal(r.Value, &event); err != nil {
					t.Fatal(err)
				}
				if event.TripID != tripID || string(r.Key) != tripID.String() || headers.Get("event_id") != event.EventID.String() {
					t.Fatal("bad event")
				}
			}
		})
	}
}
