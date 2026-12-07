package events

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
)

type CompletedEvent struct {
	EventID    uuid.UUID  `json:"event_id"`
	EventType  string     `json:"event_type"`
	TripID     uuid.UUID  `json:"trip_id"`
	UserID     uuid.UUID  `json:"user_id"`
	DriverID   uuid.UUID  `json:"driver_id"`
	Price      int64      `json:"price"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	OccurredAt time.Time  `json:"occurred_at"`
}

type Producer struct {
	publisher publisher
	metrics   metrics
	logger    *slog.Logger
	topic     string
}

func New(p publisher, m metrics, logger *slog.Logger, topic string) *Producer {
	return &Producer{publisher: p, metrics: m, logger: logger, topic: topic}
}

// Completed handles errors here, never undoing a committed trip.
func (p *Producer) Completed(ctx context.Context, t trip.Trip) {
	event := CompletedEvent{
		EventID: uuid.New(), EventType: "trip.completed", TripID: t.ID, UserID: t.UserID, DriverID: t.DriverID,
		Price: t.Price, StartedAt: t.StartedAt.UTC(), FinishedAt: t.FinishedAt, OccurredAt: time.Now().UTC(),
	}
	body, err := json.Marshal(event)
	if err == nil {
		err = p.publisher.Publish(ctx, &kgo.Record{
			Topic: p.topic, Key: []byte(t.ID.String()), Value: body,
			Headers: []kgo.RecordHeader{
				{Key: "event_type", Value: []byte(event.EventType)},
				{Key: "event_id", Value: []byte(event.EventID.String())},
				{Key: "content-type", Value: []byte("application/json")},
			},
		})
	}
	result := "ok"
	if err != nil {
		result = "error"
		p.logger.ErrorContext(ctx, "trip completed event lost", "trip_id", t.ID, "event_id", event.EventID, "error", err)
	}
	p.metrics.Published(ctx, result)
}
