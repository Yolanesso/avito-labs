package telemetry

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/mock/gomock"
)

func TestEventMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	old := otel.GetMeterProvider()
	otel.SetMeterProvider(provider)
	defer otel.SetMeterProvider(old)
	defer func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	m, err := NewEventMetrics()
	if err != nil {
		t.Fatal(err)
	}
	lag := NewMockLagReader(gomock.NewController(t))
	lag.EXPECT().Lag(gomock.Any()).Return(int64(7), nil)
	registration, err := m.ObserveLag(lag)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := registration.Unregister(); err != nil {
			t.Error(err)
		}
	}()
	ctx := context.Background()
	m.Published(ctx, "ok")
	m.Published(ctx, "error")
	for _, result := range []string{"ok", "duplicate", "dlq"} {
		m.Consumed(ctx, result)
	}
	m.PublishDuration(ctx, "trip.events.v1", 100*time.Millisecond)
	var data metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &data); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			found[m.Name] = true
			switch value := m.Data.(type) {
			case metricdata.Sum[int64]:
				want := 3
				if m.Name == "tripgo.events.published" {
					want = 2
				}
				if !value.IsMonotonic || len(value.DataPoints) != want {
					t.Fatal(m)
				}
				for _, point := range value.DataPoints {
					if point.Value != 1 {
						t.Fatal(point)
					}
					assertMetricResult(t, point.Attributes, "ok", "error", "duplicate", "dlq")
					if m.Name == "tripgo.events.published" {
						got, _ := point.Attributes.Value(attribute.Key("event_type"))
						if got.AsString() != "trip.completed" {
							t.Fatal(point)
						}
					}
				}
			case metricdata.Gauge[int64]:
				if len(value.DataPoints) != 1 || value.DataPoints[0].Value != 7 {
					t.Fatal(m)
				}
			case metricdata.Histogram[float64]:
				if len(value.DataPoints) != 1 || value.DataPoints[0].Count != 1 || value.DataPoints[0].Sum != 0.1 {
					t.Fatal(m)
				}
				got, _ := value.DataPoints[0].Attributes.Value(attribute.Key("messaging.destination.name"))
				if got.AsString() != "trip.events.v1" {
					t.Fatal(m)
				}
			}
		}
	}
	if len(found) != 4 {
		t.Fatal(found)
	}
}
