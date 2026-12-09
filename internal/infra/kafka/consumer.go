package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Yolanesso/avito-labs/internal/config"
)

type Handler interface {
	Handle(context.Context, *kgo.Record) error
}

type Consumer struct {
	cfg        config.BrokerConfig
	handler    Handler
	logger     *slog.Logger
	stop       context.CancelFunc
	cancelWork context.CancelFunc
	done       chan struct{}
}

func NewConsumer(cfg config.BrokerConfig, handler Handler, logger *slog.Logger) *Consumer {
	return &Consumer{cfg: cfg, handler: handler, logger: logger, done: make(chan struct{})}
}

func (c *Consumer) Start(ctx context.Context) {
	pollCtx, stop := context.WithCancel(ctx)
	workCtx, cancelWork := context.WithCancel(ctx)
	c.stop, c.cancelWork = stop, cancelWork
	go func() {
		defer close(c.done)
		defer cancelWork()
		c.logger.InfoContext(ctx, "command consumer started")
		defer c.logger.InfoContext(ctx, "command consumer stopped")
		for pollCtx.Err() == nil {
			if err := c.session(pollCtx, workCtx); err != nil && pollCtx.Err() == nil {
				c.logger.ErrorContext(ctx, "consumer session failed; uncommitted records will be redelivered", "error", err)
			}
			timer := time.NewTimer(c.cfg.ReconnectInterval)
			select {
			case <-pollCtx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
	}()
}

func (c *Consumer) session(pollCtx, workCtx context.Context) error {
	client, err := kgo.NewClient(kgo.SeedBrokers(c.cfg.Brokers...),
		kgo.WithContext(workCtx),
		kgo.ConsumerGroup(c.cfg.Group), kgo.ConsumeTopics(c.cfg.CommandsTopic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(), kgo.DialTimeout(c.cfg.RequestTimeout),
		kgo.RequestTimeoutOverhead(c.cfg.RequestTimeout), kgo.RebalanceTimeout(c.cfg.RebalanceTimeout))
	if err != nil {
		return fmt.Errorf("create Kafka consumer: %w", err)
	}
	defer client.CloseAllowingRebalance()
	for pollCtx.Err() == nil {
		fetches := client.PollRecords(pollCtx, c.cfg.BatchSize)
		if pollCtx.Err() != nil {
			client.AllowRebalance()
			break
		}
		fetches.EachError(func(topic string, partition int32, err error) {
			c.logger.WarnContext(workCtx, "Kafka fetch failed; client will reconnect", "topic", topic, "partition", partition, "error", err)
		})
		err := c.processBatch(pollCtx, workCtx, client, fetches)
		client.AllowRebalance()
		if err != nil {
			return err
		}
	}
	return nil
}

type committer interface {
	CommitRecords(context.Context, ...*kgo.Record) error
}

func (c *Consumer) processBatch(pollCtx, workCtx context.Context, client committer, fetches kgo.Fetches) error {
	semaphore := make(chan struct{}, c.cfg.Workers)
	var wg sync.WaitGroup
	errs := make(chan error, c.cfg.BatchSize)
	fetches.EachPartition(func(p kgo.FetchTopicPartition) {
		if len(p.Records) == 0 {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case semaphore <- struct{}{}:
				defer func() { <-semaphore }()
			case <-pollCtx.Done():
				return
			}
			for _, record := range p.Records {
				if pollCtx.Err() != nil {
					return
				}
				if err := c.handler.Handle(workCtx, record); err != nil {
					errs <- err
					return
				}
				ctx, cancel := context.WithTimeout(workCtx, c.cfg.RequestTimeout)
				err := client.CommitRecords(ctx, record)
				cancel()
				if err != nil {
					errs <- fmt.Errorf("commit command offset: %w", err)
					return
				}
			}
		}()
	})
	wg.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	return nil
}

func (c *Consumer) Shutdown(ctx context.Context) error {
	c.stop()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		c.cancelWork()
		<-c.done
		return ctx.Err()
	}
}
