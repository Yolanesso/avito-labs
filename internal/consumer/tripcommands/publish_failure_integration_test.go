//go:build integration

package tripcommands_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Yolanesso/avito-labs/internal/config"
	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	"github.com/Yolanesso/avito-labs/internal/gateway/events"
	"github.com/Yolanesso/avito-labs/internal/httpserver"
	"github.com/Yolanesso/avito-labs/internal/infra/kafka"
	"github.com/Yolanesso/avito-labs/internal/infra/telemetry"
	"github.com/Yolanesso/avito-labs/internal/repository"
	"github.com/Yolanesso/avito-labs/internal/service"
	"github.com/Yolanesso/avito-labs/internal/txmanager"
)

func TestHTTPFinishSucceedsWhenBrokerUnavailable(t *testing.T) {
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, cfg.Database.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo := repository.NewTripRepository(pool, cfg.Database.QueryTimeout)
	svc := service.NewTripService(repo, txmanager.New(pool))
	value, err := svc.Create(ctx, service.CreateTripInput{UserID: uuid.New(), DriverID: uuid.New(), Price: 1450})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, "DELETE FROM trips WHERE id = $1", value.ID); err != nil {
			t.Error(err)
		}
	}()
	cfg.Broker.Brokers = []string{"127.0.0.1:1"}
	cfg.Broker.RequestTimeout = time.Second
	metrics, err := telemetry.NewEventMetrics()
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := kafka.NewPublisher(cfg.Broker, metrics)
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	svc.SetEvents(events.New(publisher, metrics, slog.New(slog.NewJSONHandler(io.Discard, nil)), cfg.Broker.EventsTopic))
	handler := httpserver.NewHandler(pool.Ping, cfg.Database.QueryTimeout, svc)
	response := httptest.NewRecorder()
	handler.FinishTrip(response, httptest.NewRequest(http.MethodPost, "/api/v1/trips/"+value.ID.String()+"/finish", nil).WithContext(ctx), value.ID)
	if response.Code != http.StatusOK {
		t.Fatalf("finish returned %d, want 200: %s", response.Code, response.Body.String())
	}
	saved, err := repo.GetByID(ctx, value.ID)
	if err != nil || saved.Status != trip.StatusCompleted {
		t.Fatalf("trip was rolled back: %+v, %v", saved, err)
	}
}
