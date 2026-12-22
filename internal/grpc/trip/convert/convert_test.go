package convert

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
)

func TestConversions(t *testing.T) {
	now := time.Now().UTC()
	value := trip.Trip{
		ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
		StartPoint: trip.Coordinates{Latitude: 59.9, Longitude: 30.3}, EndPoint: trip.Coordinates{},
		Price: math.MaxInt64, Status: trip.StatusCompleted, StartedAt: now, FinishedAt: &now, LastPositionAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	wire := Trip(value)
	input, err := Create(&pb.CreateTripRequest{UserId: wire.UserId, DriverId: wire.DriverId, StartPoint: wire.StartPoint, EndPoint: wire.EndPoint, Price: wire.Price})
	if err != nil || input.UserID != value.UserID || input.DriverID != value.DriverID || input.StartPoint != value.StartPoint || input.Price != value.Price {
		t.Fatalf("create conversion = %+v, %v", input, err)
	}
	if wire.Status != pb.TripStatus_TRIP_STATUS_COMPLETED || !wire.FinishedAt.AsTime().Equal(now) || !wire.LastPositionAt.AsTime().Equal(now) {
		t.Fatal(wire)
	}
	p := trip.Position{ID: 42, TripID: value.ID, Coordinates: value.StartPoint, RecordedAt: now}
	encoded := Position(p)
	decoded, err := AddPosition(&pb.AddPositionRequest{TripId: encoded.TripId, Coordinates: encoded.Coordinates, RecordedAt: encoded.RecordedAt})
	if err != nil || decoded.TripID != p.TripID || decoded.Coordinates != p.Coordinates || !decoded.RecordedAt.Equal(p.RecordedAt) {
		t.Fatal(decoded, err)
	}
	zero := Trip(trip.Trip{})
	if zero.StartedAt != nil || zero.FinishedAt != nil || zero.LastPositionAt != nil || zero.CreatedAt != nil || zero.UpdatedAt != nil ||
		zero.Status != pb.TripStatus_TRIP_STATUS_UNSPECIFIED {
		t.Fatal(zero)
	}
	for _, ts := range []*timestamppb.Timestamp{nil, timestamppb.New(time.Time{})} {
		got, err := Time(ts)
		if err != nil || !got.IsZero() {
			t.Fatal(got, err)
		}
	}
	if _, err := Time(&timestamppb.Timestamp{Seconds: math.MaxInt64}); !errors.Is(err, trip.ErrValidation) {
		t.Fatal(err)
	}
	if _, err := Coordinates(nil); !errors.Is(err, trip.ErrValidation) {
		t.Fatal(err)
	}
	if _, err := Create(nil); !errors.Is(err, trip.ErrValidation) {
		t.Fatal(err)
	}
	if _, err := AddPosition(nil); !errors.Is(err, trip.ErrValidation) {
		t.Fatal(err)
	}
}
