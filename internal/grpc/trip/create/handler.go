package create

import (
	"context"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
	"github.com/Yolanesso/avito-labs/internal/grpc/domainerror"
	"github.com/Yolanesso/avito-labs/internal/grpc/trip/convert"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

type Service interface {
	Create(context.Context, create.Input) (trip.Trip, error)
}

type Handler struct{ service Service }

func New(s Service) *Handler { return &Handler{service: s} }

func (h *Handler) CreateTrip(ctx context.Context, r *pb.CreateTripRequest) (*pb.Trip, error) {
	input, err := convert.Create(r)
	if err != nil {
		return nil, domainerror.From(err)
	}
	if err := input.Validate(); err != nil {
		return nil, domainerror.From(err)
	}
	t, err := h.service.Create(ctx, input)
	if err != nil {
		return nil, domainerror.From(err)
	}
	return convert.Trip(t), nil
}
