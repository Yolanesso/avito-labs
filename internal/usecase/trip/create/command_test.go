package create_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

func TestCommandClaimsBeforeCreateAndSkipsDuplicate(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo, tx, metrics, inbox := NewMockrepository(ctrl), NewMocktxManager(ctrl), NewMockmetrics(ctrl), NewMockinbox(ctrl)
	commandID := uuid.New()
	input := create.Input{UserID: uuid.New(), DriverID: uuid.New()}
	type transactionKey struct{}
	key := transactionKey{}
	tx.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
		return fn(context.WithValue(ctx, key, true))
	}).Times(2)
	var tripID uuid.UUID
	gomock.InOrder(
		inbox.EXPECT().ClaimCommand(gomock.Any(), commandID, gomock.Any()).DoAndReturn(func(ctx context.Context, _, id uuid.UUID) (bool, error) {
			if ctx.Value(key) != true {
				t.Fatal("claim outside transaction")
			}
			tripID = id
			return true, nil
		}),
		repo.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, value trip.Trip) error {
			if ctx.Value(key) != true || value.ID != tripID {
				t.Fatal("trip and inbox are not in the same transaction")
			}
			return nil
		}),
		repo.EXPECT().AddCreatedHistory(gomock.Any(), gomock.Any()).Return(nil),
		metrics.EXPECT().Created(gomock.Any(), gomock.Any()),
		inbox.EXPECT().ClaimCommand(gomock.Any(), commandID, gomock.Any()).Return(false, nil),
	)
	u := create.New(repo, tx, metrics)
	first, duplicate, err := u.RunCommand(context.Background(), input, commandID, inbox)
	if err != nil || duplicate || first.ID != tripID {
		t.Fatal(first, duplicate, err)
	}
	_, duplicate, err = u.RunCommand(context.Background(), input, commandID, inbox)
	if err != nil || !duplicate {
		t.Fatal(duplicate, err)
	}
}
