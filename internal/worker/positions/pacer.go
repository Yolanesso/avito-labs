package positions

import (
	"context"
	"time"
)

// pacer разносит отправки всех воркеров минимум на interval, без накопления
// разрешений за время простоя. Фоновые горутины не нужны.
type pacer struct {
	interval time.Duration
	gate     chan struct{}
	next     time.Time // Защищено gate.
}

func newPacer(interval time.Duration) *pacer {
	return &pacer{interval: interval, gate: make(chan struct{}, 1)}
}

func (p *pacer) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case p.gate <- struct{}{}:
	}
	defer func() { <-p.gate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if delay := time.Until(p.next); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.next = time.Now().Add(p.interval)
	return nil
}
