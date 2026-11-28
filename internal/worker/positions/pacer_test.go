package positions

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestPacerSpacesConcurrentWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const count = 12
		const interval = 100 * time.Millisecond
		p := newPacer(interval)
		starts := make(chan time.Time, count)
		var wg sync.WaitGroup
		for range count {
			wg.Go(func() {
				if err := p.wait(context.Background()); err != nil {
					t.Error(err)
					return
				}
				starts <- time.Now()
			})
		}
		wg.Wait()
		close(starts)
		times := make([]time.Time, 0, count)
		for start := range starts {
			times = append(times, start)
		}
		slices.SortFunc(times, time.Time.Compare)
		if len(times) != count {
			t.Fatalf("starts = %d, want %d", len(times), count)
		}
		for i := 1; i < len(times); i++ {
			if gap := times[i].Sub(times[i-1]); gap < interval {
				t.Errorf("gap = %s, want >= %s", gap, interval)
			}
		}
	})
}

func TestPacerDoesNotAccumulatePermitsWhileIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(time.Second)
		ctx := context.Background()
		if err := p.wait(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		start := time.Now()
		if err := p.wait(ctx); err != nil {
			t.Fatal(err)
		}
		if !time.Now().Equal(start) {
			t.Fatal("first request after idle must not wait")
		}
		if err := p.wait(ctx); err != nil {
			t.Fatal(err)
		}
		if gap := time.Since(start); gap != time.Second {
			t.Fatalf("second request after idle waited %s", gap)
		}
	})
}

func TestPacerCancellationReleasesGateWithoutConsumingPermit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(time.Second)
		if err := p.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		result := make(chan error, 1)
		go func() { result <- p.wait(ctx) }()
		synctest.Wait() // Вторая отправка ждёт таймер, удерживая gate.

		waitCtx, cancelWait := context.WithCancel(context.Background())
		gateResult := make(chan error, 1)
		go func() { gateResult <- p.wait(waitCtx) }()
		synctest.Wait()
		cancelWait()
		if err := <-gateResult; !errors.Is(err, context.Canceled) {
			t.Fatalf("gate wait error = %v", err)
		}
		time.Sleep(100 * time.Millisecond)
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("timer wait error = %v", err)
		}
		start := time.Now()
		if err := p.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
		if gap := time.Since(start); gap != 900*time.Millisecond {
			t.Fatalf("cancelled wait consumed a permit: gap = %s", gap)
		}
	})
}
