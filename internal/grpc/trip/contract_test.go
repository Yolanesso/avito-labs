//go:generate go tool mockgen -source=contract_test.go -destination=mocks_test.go -package=trip

package trip

import (
	"context"

	"github.com/google/uuid"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

type tripService interface {
	Create(context.Context, create.Input) (trip.Trip, error)
	GetByID(context.Context, uuid.UUID) (trip.Trip, error)
	Finish(context.Context, uuid.UUID) (trip.Trip, error)
}
type positionService interface {
	Save(context.Context, trip.Position) (trip.Position, error)
	List(context.Context, uuid.UUID) ([]trip.Position, error)
}

var (
	_ tripService     = (*MocktripService)(nil)
	_ positionService = (*MockpositionService)(nil)
)
