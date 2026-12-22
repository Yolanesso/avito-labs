//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=events

package events

import (
	"context"

	"github.com/twmb/franz-go/pkg/kgo"
)

type (
	publisher interface {
		Publish(context.Context, *kgo.Record) error
	}
	metrics interface{ Published(context.Context, string) }
)
