//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=tripcommands

package tripcommands

import (
	"context"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

type creator interface {
	RunCommand(context.Context, create.Input, uuid.UUID, create.Inbox) (trip.Trip, bool, error)
}
type (
	publisher interface {
		Publish(context.Context, *kgo.Record) error
	}
	metrics interface{ Consumed(context.Context, string) }
)
