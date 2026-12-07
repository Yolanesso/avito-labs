package tripcommands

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
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	"github.com/Yolanesso/avito-labs/internal/infra/kafka"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

func validRecord(t *testing.T) (*kgo.Record, command) {
	t.Helper()
	zero := 0.0
	price := int64(1450)
	c := command{
		CommandID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Price: &price,
		StartPoint: &point{&zero, &zero}, EndPoint: &point{&zero, &zero}, IssuedAt: time.Now().UTC(),
	}
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return &kgo.Record{
		Topic: "trip.commands.v1", Partition: 2, Offset: 42, Key: []byte(c.DriverID.String()), Value: body,
		Headers: []kgo.RecordHeader{{Key: "content-type", Value: []byte("application/json")}},
	}, c
}

func TestCommands(t *testing.T) {
	ctrl := gomock.NewController(t)
	creator, publisher, metrics := NewMockcreator(ctrl), NewMockpublisher(ctrl), NewMockmetrics(ctrl)
	h := New(creator, nil, publisher, metrics, slog.New(slog.NewJSONHandler(io.Discard, nil)), "trip.commands.v1.dlq", time.Second)
	r, c := validRecord(t)
	gomock.InOrder(
		creator.EXPECT().RunCommand(gomock.Any(), gomock.Any(), c.CommandID, nil).Return(trip.Trip{ID: uuid.New()}, false, nil),
		metrics.EXPECT().Consumed(gomock.Any(), "ok"),
		creator.EXPECT().RunCommand(gomock.Any(), gomock.Any(), c.CommandID, nil).Return(trip.Trip{}, true, nil),
		metrics.EXPECT().Consumed(gomock.Any(), "duplicate"),
	)
	for range 2 {
		if err := h.Handle(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDLQThenNextMessage(t *testing.T) {
	for _, scenario := range []string{"invalid_json", "missing_fields", "wrong_key", "negative_price", "busy", "database_error", "deadline"} {
		t.Run(scenario, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			creator, publisher, metrics := NewMockcreator(ctrl), NewMockpublisher(ctrl), NewMockmetrics(ctrl)
			h := New(creator, nil, publisher, metrics, slog.New(slog.NewJSONHandler(io.Discard, nil)), "trip.commands.v1.dlq", time.Second)
			bad, c := validRecord(t)
			switch scenario {
			case "invalid_json":
				bad.Value = []byte("{")
			case "missing_fields":
				bad.Value = []byte("{}")
			case "wrong_key":
				bad.Key = []byte("wrong")
			case "negative_price":
				bad.Value = []byte(`{"command_id":"` + c.CommandID.String() + `","user_id":"` + c.UserID.String() + `","driver_id":"` + c.DriverID.String() + `","start_point":{"latitude":0,"longitude":0},"end_point":{"latitude":0,"longitude":0},"price":-1,"issued_at":"2026-08-24T12:00:00Z"}`)
			default:
				cause := errors.New("database failure")
				if scenario == "busy" {
					cause = trip.ErrDriverBusy
				}
				if scenario == "deadline" {
					cause = context.DeadlineExceeded
				}
				creator.EXPECT().RunCommand(gomock.Any(), gomock.Any(), c.CommandID, nil).Return(trip.Trip{}, false, cause)
			}
			publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, got *kgo.Record) error {
				headers := kafka.HeaderCarrier{Record: got}
				if ctx.Err() != nil {
					t.Fatal("DLQ context expired with business context")
				}
				if got.Topic != "trip.commands.v1.dlq" || string(got.Value) != string(bad.Value) || string(got.Key) != string(bad.Key) ||
					headers.Get("dlq.original_topic") != bad.Topic || headers.Get("dlq.original_partition") != "2" ||
					headers.Get("dlq.original_offset") != "42" || headers.Get("dlq.error") == "" || headers.Get("dlq.reason") == "" ||
					headers.Get("content-type") != "application/json" {
					t.Fatalf("bad DLQ: %+v", got)
				}
				if _, err := time.Parse(time.RFC3339Nano, headers.Get("dlq.occurred_at")); err != nil {
					t.Fatal(err)
				}
				return nil
			})
			metrics.EXPECT().Consumed(gomock.Any(), "dlq")
			if err := h.Handle(context.Background(), bad); err != nil {
				t.Fatal(err)
			}
			next, nextCommand := validRecord(t)
			creator.EXPECT().RunCommand(gomock.Any(), gomock.Any(), nextCommand.CommandID, nil).Return(trip.Trip{}, false, nil)
			metrics.EXPECT().Consumed(gomock.Any(), "ok")
			if err := h.Handle(context.Background(), next); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDLQFailureIsNotAcknowledged(t *testing.T) {
	ctrl := gomock.NewController(t)
	publisher, metrics := NewMockpublisher(ctrl), NewMockmetrics(ctrl)
	failure := errors.New("DLQ unavailable")
	publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(failure)
	h := New(nil, nil, publisher, metrics, slog.New(slog.NewJSONHandler(io.Discard, nil)), "dlq", time.Second)
	err := h.Handle(context.Background(), &kgo.Record{Value: []byte("broken")})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestConsumerContinuesW3CTrace(t *testing.T) {
	provider := sdktrace.NewTracerProvider()
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(old)
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	ctx, parent := provider.Tracer("test").Start(context.Background(), "publish")
	defer parent.End()
	record, c := validRecord(t)
	propagation.TraceContext{}.Inject(ctx, kafka.HeaderCarrier{Record: record})
	ctrl := gomock.NewController(t)
	creator, metrics := NewMockcreator(ctrl), NewMockmetrics(ctrl)
	creator.EXPECT().RunCommand(gomock.Any(), gomock.Any(), c.CommandID, nil).DoAndReturn(
		func(ctx context.Context, _ create.Input, _ uuid.UUID, _ create.Inbox) (trip.Trip, bool, error) {
			got := trace.SpanContextFromContext(ctx)
			if got.TraceID() != parent.SpanContext().TraceID() || got.SpanID() == parent.SpanContext().SpanID() {
				t.Fatal("consume did not continue the propagated trace")
			}
			return trip.Trip{}, false, nil
		},
	)
	metrics.EXPECT().Consumed(gomock.Any(), "ok")
	h := New(creator, nil, nil, metrics, nil, "dlq", time.Second)
	if err := h.Handle(context.Background(), record); err != nil {
		t.Fatal(err)
	}
}
