package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/Yolanesso/avito-labs/internal/config"
)

type publishMetrics interface {
	PublishDuration(context.Context, string, time.Duration)
}

type Publisher struct {
	client  *kgo.Client
	cfg     config.BrokerConfig
	metrics publishMetrics
}

func NewPublisher(cfg config.BrokerConfig, metrics publishMetrics) (*Publisher, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProduceRequestTimeout(cfg.RequestTimeout), kgo.RecordDeliveryTimeout(cfg.RequestTimeout),
		kgo.DialTimeout(cfg.RequestTimeout), kgo.RequestTimeoutOverhead(cfg.RequestTimeout))
	if err != nil {
		return nil, fmt.Errorf("create Kafka publisher: %w", err)
	}
	return &Publisher{client: client, cfg: cfg, metrics: metrics}, nil
}

func (p *Publisher) Publish(ctx context.Context, record *kgo.Record) error {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.RequestTimeout)
	defer cancel()
	ctx, span := otel.Tracer("tripgo/kafka").Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.destination.name", record.Topic)))
	defer span.End()
	propagation.TraceContext{}.Inject(ctx, HeaderCarrier{Record: record})
	start := time.Now()
	defer func() { p.metrics.PublishDuration(ctx, record.Topic, time.Since(start)) }()
	if err := p.client.ProduceSync(ctx, record).FirstErr(); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		return fmt.Errorf("publish to %s: %w", record.Topic, err)
	}
	return nil
}

func (p *Publisher) Lag(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.RequestTimeout)
	defer cancel()
	groups, err := kadm.NewClient(p.client).Lag(ctx, p.cfg.Group)
	if err != nil {
		return 0, err
	}
	group, ok := groups[p.cfg.Group]
	if !ok {
		return 0, fmt.Errorf("group not found")
	}
	if err := group.Error(); err != nil {
		return 0, err
	}
	return group.Lag.Total(), nil
}

func (p *Publisher) Close() { p.client.Close() }

type HeaderCarrier struct{ Record *kgo.Record }

func (c HeaderCarrier) Get(key string) string {
	for _, h := range c.Record.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

func (c HeaderCarrier) Set(key, value string) {
	for i := range c.Record.Headers {
		if c.Record.Headers[i].Key == key {
			c.Record.Headers[i].Value = []byte(value)
			return
		}
	}
	c.Record.Headers = append(c.Record.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

func (c HeaderCarrier) Keys() []string {
	keys := make([]string, 0, len(c.Record.Headers))
	for _, h := range c.Record.Headers {
		keys = append(keys, h.Key)
	}
	return keys
}
