package trip

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/Yolanesso/avito-labs/internal/domain/trip"
	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
)

func TestMethods(t *testing.T) {
	id := uuid.New()
	value := domain.Trip{ID: id, UserID: uuid.New(), DriverID: uuid.New(), Status: domain.StatusActive, Price: 1450}
	pos := domain.Position{ID: 1, TripID: id, RecordedAt: time.Now().UTC()}
	for _, method := range []string{"CreateTrip", "GetTrip", "FinishTrip", "AddPosition", "ListPositions"} {
		for _, scenario := range []struct {
			name string
			err  error
			code codes.Code
		}{
			{"ok", nil, codes.OK},
			{"validation", domain.ErrValidation, codes.InvalidArgument},
			{"not_found", domain.ErrTripNotFound, codes.NotFound},
			{"completed", domain.ErrTripCompleted, codes.FailedPrecondition},
			{"busy", domain.ErrDriverBusy, codes.AlreadyExists},
			{"internal", errors.New("secret SQL details"), codes.Internal},
		} {
			t.Run(method+"/"+scenario.name, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				trips, positions := NewMocktripService(ctrl), NewMockpositionService(ctrl)
				server := New(trips, positions)
				// Wrapped errors must map just like the original domain error.
				err := scenario.err
				if err != nil {
					err = fmt.Errorf("operation: %w", err)
				}
				ctx := context.Background()
				var gotErr error
				switch method {
				case "CreateTrip":
					trips.EXPECT().Create(gomock.Any(), gomock.Any()).Return(value, err)
					got, callErr := server.CreateTrip(ctx, &pb.CreateTripRequest{
						UserId: value.UserID.String(), DriverId: value.DriverID.String(),
						StartPoint: &pb.Coordinates{}, EndPoint: &pb.Coordinates{}, Price: 1450,
					})
					gotErr = callErr
					if err == nil && (got.GetId() != id.String() || got.GetPrice() != value.Price) {
						t.Fatal(got)
					}
				case "GetTrip":
					trips.EXPECT().GetByID(gomock.Any(), id).Return(value, err)
					got, callErr := server.GetTrip(ctx, &pb.GetTripRequest{TripId: id.String()})
					gotErr = callErr
					if err == nil && got.GetId() != id.String() {
						t.Fatal(got)
					}
				case "FinishTrip":
					trips.EXPECT().Finish(gomock.Any(), id).Return(value, err)
					got, callErr := server.FinishTrip(ctx, &pb.FinishTripRequest{TripId: id.String()})
					gotErr = callErr
					if err == nil && got.GetId() != id.String() {
						t.Fatal(got)
					}
				case "AddPosition":
					positions.EXPECT().Save(gomock.Any(), gomock.Any()).Return(pos, err)
					got, callErr := server.AddPosition(ctx, &pb.AddPositionRequest{TripId: id.String(), Coordinates: &pb.Coordinates{}, RecordedAt: timestamppb.New(pos.RecordedAt)})
					gotErr = callErr
					if err == nil && got.GetId() != pos.ID {
						t.Fatal(got)
					}
				case "ListPositions":
					positions.EXPECT().List(gomock.Any(), id).Return([]domain.Position{pos}, err)
					got, callErr := server.ListPositions(ctx, &pb.ListPositionsRequest{TripId: id.String()})
					gotErr = callErr
					if err == nil && (len(got.Positions) != 1 || got.Positions[0].Id != pos.ID) {
						t.Fatal(got)
					}
				}
				if status.Code(gotErr) != scenario.code {
					t.Fatalf("error = %v, want %s", gotErr, scenario.code)
				}
				if scenario.code == codes.Internal && status.Convert(gotErr).Message() != "internal server error" {
					t.Fatal("internal error leaked")
				}
			})
		}
	}
}

func TestNilRequests(t *testing.T) {
	s := New(nil, nil)
	ctx := context.Background()
	_, a := s.CreateTrip(ctx, nil)
	_, b := s.GetTrip(ctx, nil)
	_, c := s.FinishTrip(ctx, nil)
	_, d := s.AddPosition(ctx, nil)
	_, e := s.ListPositions(ctx, nil)
	for _, err := range []error{a, b, c, d, e} {
		if status.Code(err) != codes.InvalidArgument {
			t.Fatal(err)
		}
	}
}
