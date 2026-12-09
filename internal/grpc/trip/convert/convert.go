package convert

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

func ID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%w: a non-empty UUID is required", trip.ErrValidation)
	}
	return id, nil
}

func Coordinates(p *pb.Coordinates) (trip.Coordinates, error) {
	if p == nil {
		return trip.Coordinates{}, fmt.Errorf("%w: coordinates are required", trip.ErrValidation)
	}
	return trip.Coordinates{Latitude: p.Latitude, Longitude: p.Longitude}, nil
}

func Create(r *pb.CreateTripRequest) (create.Input, error) {
	user, err := ID(r.GetUserId())
	if err != nil {
		return create.Input{}, err
	}
	driver, err := ID(r.GetDriverId())
	if err != nil {
		return create.Input{}, err
	}
	start, err := Coordinates(r.GetStartPoint())
	if err != nil {
		return create.Input{}, err
	}
	end, err := Coordinates(r.GetEndPoint())
	if err != nil {
		return create.Input{}, err
	}
	return create.Input{UserID: user, DriverID: driver, StartPoint: start, EndPoint: end, Price: r.GetPrice()}, nil
}

func Time(t *timestamppb.Timestamp) (time.Time, error) {
	if t == nil {
		return time.Time{}, nil
	}
	if err := t.CheckValid(); err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid timestamp", trip.ErrValidation)
	}
	return t.AsTime().UTC(), nil
}

func Timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return Timestamp(*t)
}

func Trip(t trip.Trip) *pb.Trip {
	state := pb.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch t.Status {
	case trip.StatusActive:
		state = pb.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		state = pb.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &pb.Trip{
		Id: t.ID.String(), UserId: t.UserID.String(), DriverId: t.DriverID.String(),
		StartPoint: point(t.StartPoint), EndPoint: point(t.EndPoint), Price: t.Price, Status: state,
		StartedAt: Timestamp(t.StartedAt), FinishedAt: optionalTime(t.FinishedAt),
		LastPositionAt: optionalTime(t.LastPositionAt), CreatedAt: Timestamp(t.CreatedAt), UpdatedAt: Timestamp(t.UpdatedAt),
	}
}

func point(p trip.Coordinates) *pb.Coordinates {
	return &pb.Coordinates{Latitude: p.Latitude, Longitude: p.Longitude}
}

func Position(p trip.Position) *pb.Position {
	return &pb.Position{Id: p.ID, TripId: p.TripID.String(), Coordinates: point(p.Coordinates), RecordedAt: Timestamp(p.RecordedAt)}
}

func AddPosition(r *pb.AddPositionRequest) (trip.Position, error) {
	id, err := ID(r.GetTripId())
	if err != nil {
		return trip.Position{}, err
	}
	p, err := Coordinates(r.GetCoordinates())
	if err != nil {
		return trip.Position{}, err
	}
	recorded, err := Time(r.GetRecordedAt())
	if err != nil {
		return trip.Position{}, err
	}
	return trip.Position{TripID: id, Coordinates: p, RecordedAt: recorded}, nil
}
