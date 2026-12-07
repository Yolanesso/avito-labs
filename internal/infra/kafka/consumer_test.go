package kafka

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/Yolanesso/avito-labs/internal/config"
)

func batch(partitions ...[]*kgo.Record) kgo.Fetches {
	result := kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: "commands"}}}}
	for i, records := range partitions {
		result[0].Topics[0].Partitions = append(result[0].Topics[0].Partitions, kgo.FetchPartition{Partition: int32(i), Records: records})
	}
	return result
}

func TestPartitionOrderAndIndependence(t *testing.T) {
	defer goleak.VerifyNone(t)
	ctrl := gomock.NewController(t)
	handler, commit := NewMockrecordHandler(ctrl), NewMockrecordCommitter(ctrl)
	first, second, other := &kgo.Record{Partition: 0, Offset: 0}, &kgo.Record{Partition: 0, Offset: 1}, &kgo.Record{Partition: 1, Offset: 0}
	entered, release := make(chan struct{}), make(chan struct{})
	handler.EXPECT().Handle(gomock.Any(), first).DoAndReturn(func(context.Context, *kgo.Record) error {
		close(entered)
		<-release
		return nil
	})
	commitFirst := commit.EXPECT().CommitRecords(gomock.Any(), first).Return(nil)
	handler.EXPECT().Handle(gomock.Any(), second).After(commitFirst).Return(nil)
	commit.EXPECT().CommitRecords(gomock.Any(), second).Return(nil)
	handler.EXPECT().Handle(gomock.Any(), other).DoAndReturn(func(context.Context, *kgo.Record) error {
		<-entered
		close(release) // This partition progresses while the first one is blocked.
		return nil
	})
	commit.EXPECT().CommitRecords(gomock.Any(), other).Return(nil)
	c := NewConsumer(config.BrokerConfig{Workers: 2, BatchSize: 3, RequestTimeout: time.Second}, handler, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.processBatch(ctx, ctx, commit, batch([]*kgo.Record{first, second}, []*kgo.Record{other})); err != nil {
		t.Fatal(err)
	}
}

func TestNoCommitOrNextRecordOnDeliveryFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	handler, commit := NewMockrecordHandler(ctrl), NewMockrecordCommitter(ctrl)
	first, second := &kgo.Record{Offset: 0}, &kgo.Record{Offset: 1}
	failure := errors.New("DLQ unavailable")
	handler.EXPECT().Handle(gomock.Any(), first).Return(failure)
	c := NewConsumer(config.BrokerConfig{Workers: 1, BatchSize: 2}, handler, nil)
	if err := c.processBatch(context.Background(), context.Background(), commit, batch([]*kgo.Record{first, second})); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestStopFinishesCurrentRecord(t *testing.T) {
	defer goleak.VerifyNone(t)
	ctrl := gomock.NewController(t)
	handler, commit := NewMockrecordHandler(ctrl), NewMockrecordCommitter(ctrl)
	pollCtx, stop := context.WithCancel(context.Background())
	defer stop()
	first, second := &kgo.Record{Offset: 0}, &kgo.Record{Offset: 1}
	handler.EXPECT().Handle(gomock.Any(), first).DoAndReturn(func(ctx context.Context, _ *kgo.Record) error {
		stop()
		if ctx.Err() != nil {
			t.Fatal("processing context cancelled before draining current message")
		}
		return nil
	})
	commit.EXPECT().CommitRecords(gomock.Any(), first).Return(nil)
	c := NewConsumer(config.BrokerConfig{Workers: 1, BatchSize: 2, RequestTimeout: time.Second}, handler, nil)
	if err := c.processBatch(pollCtx, context.Background(), commit, batch([]*kgo.Record{first, second})); err != nil {
		t.Fatal(err)
	}
}

func TestBoundedWorkers(t *testing.T) {
	defer goleak.VerifyNone(t)
	ctrl := gomock.NewController(t)
	handler, commit := NewMockrecordHandler(ctrl), NewMockrecordCommitter(ctrl)
	var active atomic.Int32
	handler.EXPECT().Handle(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, *kgo.Record) error {
		if active.Add(1) > 1 {
			t.Error("worker limit exceeded")
		}
		active.Add(-1)
		return nil
	}).Times(3)
	commit.EXPECT().CommitRecords(gomock.Any(), gomock.Any()).Return(nil).Times(3)
	c := NewConsumer(config.BrokerConfig{Workers: 1, BatchSize: 3, RequestTimeout: time.Second}, handler, nil)
	if err := c.processBatch(context.Background(), context.Background(), commit, batch(
		[]*kgo.Record{{Partition: 0}}, []*kgo.Record{{Partition: 1}}, []*kgo.Record{{Partition: 2}},
	)); err != nil {
		t.Fatal(err)
	}
}
