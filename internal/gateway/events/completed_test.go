package events

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/mock/gomock"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	"github.com/Yolanesso/avito-labs/internal/infra/kafka"
)

func TestCompleted(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "ok", true: "error"}[failed], func(t *testing.T) {
			ctrl := gomock.NewController(t)
			publisher, metrics := NewMockpublisher(ctrl), NewMockmetrics(ctrl)
			now := time.Now().UTC()
			value := trip.Trip{ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Price: 1450, StartedAt: now, FinishedAt: &now}
			publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, r *kgo.Record) error {
				var event CompletedEvent
				if err := json.Unmarshal(r.Value, &event); err != nil {
					t.Fatal(err)
				}
				h := kafka.HeaderCarrier{Record: r}
				if r.Topic != "trip.events.v1" || string(r.Key) != value.ID.String() || event.TripID != value.ID ||
					event.UserID != value.UserID || event.DriverID != value.DriverID || event.Price != value.Price ||
					!event.StartedAt.Equal(now) || event.FinishedAt == nil || !event.FinishedAt.Equal(now) || event.OccurredAt.IsZero() ||
					event.EventID == uuid.Nil || h.Get("event_id") != event.EventID.String() || h.Get("event_type") != "trip.completed" ||
					h.Get("content-type") != "application/json" || event.EventType != "trip.completed" {
					t.Fatalf("bad event: %+v, %+v", event, r)
				}
				if failed {
					return errors.New("broker unavailable")
				}
				return nil
			})
			result := "ok"
			if failed {
				result = "error"
			}
			metrics.EXPECT().Published(gomock.Any(), result)
			New(publisher, metrics, slog.New(slog.NewJSONHandler(io.Discard, nil)), "trip.events.v1").Completed(context.Background(), value)
		})
	}
}
