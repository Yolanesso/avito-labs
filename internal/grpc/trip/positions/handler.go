package positions

import (
	"context"

	"github.com/google/uuid"

	"github.com/Yolanesso/avito-labs/internal/domain/trip"
	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
	"github.com/Yolanesso/avito-labs/internal/grpc/domainerror"
	"github.com/Yolanesso/avito-labs/internal/grpc/trip/convert"
)

type Service interface {
	Save(context.Context, trip.Position) (trip.Position, error)
	List(context.Context, uuid.UUID) ([]trip.Position, error)
}

type Handler struct{ service Service }

func New(s Service) *Handler { return &Handler{service: s} }

func (h *Handler) AddPosition(ctx context.Context, r *pb.AddPositionRequest) (*pb.Position, error) {
	p, err := convert.AddPosition(r)
	if err != nil {
		return nil, domainerror.From(err)
	}
	saved, err := h.service.Save(ctx, p)
	if err != nil {
		return nil, domainerror.From(err)
	}
	return convert.Position(saved), nil
}

func (h *Handler) ListPositions(ctx context.Context, r *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	id, err := convert.ID(r.GetTripId())
	if err != nil {
		return nil, domainerror.From(err)
	}
	values, err := h.service.List(ctx, id)
	if err != nil {
		return nil, domainerror.From(err)
	}
	result := &pb.ListPositionsResponse{Positions: make([]*pb.Position, 0, len(values))}
	for _, p := range values {
		result.Positions = append(result.Positions, convert.Position(p))
	}
	return result, nil
}
