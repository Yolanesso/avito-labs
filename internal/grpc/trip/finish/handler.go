package finish

import (
	"context"

	"github.com/google/uuid"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
	"github.com/Yolanesso/avito-labs/internal/grpc/domainerror"
	"github.com/Yolanesso/avito-labs/internal/grpc/trip/convert"
)

type Service interface {
	Finish(context.Context, uuid.UUID) (trip.Trip, error)
}

type Handler struct{ service Service }

func New(s Service) *Handler { return &Handler{service: s} }

func (h *Handler) FinishTrip(ctx context.Context, r *pb.FinishTripRequest) (*pb.Trip, error) {
	id, err := convert.ID(r.GetTripId())
	if err != nil {
		return nil, domainerror.From(err)
	}
	t, err := h.service.Finish(ctx, id)
	if err != nil {
		return nil, domainerror.From(err)
	}
	return convert.Trip(t), nil
}
