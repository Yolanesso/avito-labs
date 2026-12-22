//go:generate go tool mockgen -source=events.go -destination=events_mocks_test.go -package=telemetry

package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type EventMetrics struct {
	published metric.Int64Counter
	consumed  metric.Int64Counter
	duration  metric.Float64Histogram
	lag       metric.Int64ObservableGauge
}

func NewEventMetrics() (*EventMetrics, error) {
	m := otel.Meter("tripgo/events")
	published, err := m.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}
	consumed, err := m.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}
	duration, err := m.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	lag, err := m.Int64ObservableGauge("tripgo.consumer.lag")
	if err != nil {
		return nil, err
	}
	return &EventMetrics{published: published, consumed: consumed, duration: duration, lag: lag}, nil
}

func (m *EventMetrics) Published(ctx context.Context, result string) {
	m.published.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", "trip.completed"), attribute.String("result", result)))
}

func (m *EventMetrics) Consumed(ctx context.Context, result string) {
	m.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *EventMetrics) PublishDuration(ctx context.Context, topic string, duration time.Duration) {
	m.duration.Record(ctx, duration.Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", topic)))
}

type LagReader interface {
	Lag(context.Context) (int64, error)
}

func (m *EventMetrics) ObserveLag(reader LagReader) (metric.Registration, error) {
	return otel.Meter("tripgo/events").RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		value, err := reader.Lag(ctx)
		if err != nil {
			return fmt.Errorf("consumer lag: %w", err)
		}
		observer.ObserveInt64(m.lag, value)
		return nil
	}, m.lag)
}
