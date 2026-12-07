package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	"github.com/Yolanesso/avito-labs/internal/infra/kafka"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}
type command struct {
	CommandID  uuid.UUID `json:"command_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	StartPoint *point    `json:"start_point"`
	EndPoint   *point    `json:"end_point"`
	Price      *int64    `json:"price"`
	IssuedAt   time.Time `json:"issued_at"`
}

func decode(record *kgo.Record) (command, create.Input, error) {
	var c command
	if err := json.Unmarshal(record.Value, &c); err != nil {
		return c, create.Input{}, fmt.Errorf("%w: invalid JSON", trip.ErrValidation)
	}
	if c.CommandID == uuid.Nil || c.IssuedAt.IsZero() || c.Price == nil ||
		c.StartPoint == nil || c.EndPoint == nil || c.StartPoint.Latitude == nil ||
		c.StartPoint.Longitude == nil || c.EndPoint.Latitude == nil || c.EndPoint.Longitude == nil {
		return c, create.Input{}, fmt.Errorf("%w: required command fields missing", trip.ErrValidation)
	}
	if string(record.Key) != c.DriverID.String() {
		return c, create.Input{}, fmt.Errorf("%w: message key must equal driver_id", trip.ErrValidation)
	}
	input := create.Input{
		UserID: c.UserID, DriverID: c.DriverID, Price: *c.Price,
		StartPoint: trip.Coordinates{Latitude: *c.StartPoint.Latitude, Longitude: *c.StartPoint.Longitude},
		EndPoint:   trip.Coordinates{Latitude: *c.EndPoint.Latitude, Longitude: *c.EndPoint.Longitude},
	}
	return c, input, input.Validate()
}

type Handler struct {
	creator   creator
	inbox     create.Inbox
	publisher publisher
	metrics   metrics
	logger    *slog.Logger
	dlq       string
	timeout   time.Duration
}

func New(c creator, inbox create.Inbox, p publisher, m metrics, logger *slog.Logger, dlq string, timeout time.Duration) *Handler {
	return &Handler{creator: c, inbox: inbox, publisher: p, metrics: m, logger: logger, dlq: dlq, timeout: timeout}
}

// Handle returns nil only when the command succeeded, was a duplicate, or reached the DLQ.
func (h *Handler) Handle(ctx context.Context, record *kgo.Record) error {
	ctx = propagation.TraceContext{}.Extract(ctx, kafka.HeaderCarrier{Record: record})
	ctx, span := otel.Tracer("tripgo/kafka").Start(ctx, "consume", trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("messaging.destination.name", record.Topic)))
	defer span.End()
	c, input, err := decode(record)
	duplicate := false
	if err == nil {
		processCtx, cancel := context.WithTimeout(ctx, h.timeout)
		_, duplicate, err = h.creator.RunCommand(processCtx, input, c.CommandID, h.inbox)
		cancel()
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "command failed")
		if err := h.deadLetter(ctx, record, err); err != nil {
			return err
		}
		h.metrics.Consumed(ctx, "dlq")
		return nil
	}
	result := "ok"
	if duplicate {
		result = "duplicate"
	}
	h.metrics.Consumed(ctx, result)
	return nil
}

func (h *Handler) deadLetter(ctx context.Context, record *kgo.Record, cause error) error {
	reason := "processing_error"
	if errors.Is(cause, trip.ErrValidation) {
		reason = "validation_error"
	}
	copyRecord := &kgo.Record{
		Topic: h.dlq, Key: record.Key, Value: record.Value,
		Headers: append([]kgo.RecordHeader(nil), record.Headers...),
	}
	headers := kafka.HeaderCarrier{Record: copyRecord}
	for key, value := range map[string]string{
		"dlq.reason": reason, "dlq.error": cause.Error(), "dlq.original_topic": record.Topic,
		"dlq.original_partition": strconv.FormatInt(int64(record.Partition), 10),
		"dlq.original_offset":    strconv.FormatInt(record.Offset, 10), "dlq.occurred_at": time.Now().UTC().Format(time.RFC3339Nano),
	} {
		headers.Set(key, value)
	}
	// Publishing has its own broker timeout. Even a timed-out business operation must reach DLQ.
	if err := h.publisher.Publish(ctx, copyRecord); err != nil {
		return fmt.Errorf("send command to DLQ: %w", err)
	}
	h.logger.ErrorContext(ctx, "command sent to DLQ", "topic", record.Topic,
		"partition", record.Partition, "offset", record.Offset, "reason", reason, "error", cause)
	return nil
}
