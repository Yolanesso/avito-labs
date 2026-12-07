package create

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
)

type Input struct {
	UserID     uuid.UUID
	DriverID   uuid.UUID
	StartPoint trip.Coordinates
	EndPoint   trip.Coordinates
	Price      int64
}

func (i Input) Validate() error {
	if i.UserID == uuid.Nil || i.DriverID == uuid.Nil || i.Price < 0 {
		return fmt.Errorf("%w: user_id, driver_id and non-negative price are required", trip.ErrValidation)
	}
	if err := trip.ValidateCoordinates(i.StartPoint); err != nil {
		return err
	}
	return trip.ValidateCoordinates(i.EndPoint)
}

type UseCase struct {
	repository repository
	txManager  txManager
	metrics    metrics
}

func New(repository repository, txManager txManager, metrics metrics) *UseCase {
	return &UseCase{repository: repository, txManager: txManager, metrics: metrics}
}

func (u *UseCase) Run(ctx context.Context, input Input) (trip.Trip, error) {
	value, _, err := u.run(ctx, input, uuid.Nil, nil)
	return value, err
}

// RunCommand claims the inbox entry before creating the trip, in the same transaction.
// The deferred FK is checked at commit, once the new trip exists.
func (u *UseCase) RunCommand(ctx context.Context, input Input, commandID uuid.UUID, inbox Inbox) (trip.Trip, bool, error) {
	if inbox == nil {
		return trip.Trip{}, false, fmt.Errorf("command inbox is required")
	}
	if err := input.Validate(); err != nil {
		return trip.Trip{}, false, err
	}
	if commandID == uuid.Nil {
		return trip.Trip{}, false, fmt.Errorf("%w: command_id is required", trip.ErrValidation)
	}
	return u.run(ctx, input, commandID, inbox)
}

type Inbox interface {
	ClaimCommand(context.Context, uuid.UUID, uuid.UUID) (bool, error)
}

func (u *UseCase) run(ctx context.Context, input Input, commandID uuid.UUID, inbox Inbox) (trip.Trip, bool, error) {
	now := time.Now().UTC()
	newTrip := trip.Trip{
		ID:         uuid.New(),
		UserID:     input.UserID,
		DriverID:   input.DriverID,
		StartPoint: input.StartPoint,
		EndPoint:   input.EndPoint,
		Price:      input.Price,
		Status:     trip.StatusActive,
		StartedAt:  now,
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	duplicate := false
	err := u.txManager.Do(ctx, func(ctx context.Context) error {
		if inbox != nil {
			claimed, err := inbox.ClaimCommand(ctx, commandID, newTrip.ID)
			if err != nil {
				return err
			}
			if !claimed {
				duplicate = true
				return nil
			}
		}
		if err := u.repository.Create(ctx, newTrip); err != nil {
			return err
		}
		return u.repository.AddCreatedHistory(ctx, newTrip.ID)
	})
	if err != nil {
		return trip.Trip{}, false, err
	}
	if duplicate {
		return trip.Trip{}, true, nil
	}

	if u.metrics != nil {
		u.metrics.Created(ctx, newTrip.ID)
	}
	return newTrip, false, nil
}
