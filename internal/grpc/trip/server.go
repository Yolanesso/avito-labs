package trip

import (
	"context"

	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
	"github.com/Yolanesso/avito-labs/internal/grpc/trip/create"
	"github.com/Yolanesso/avito-labs/internal/grpc/trip/finish"
	"github.com/Yolanesso/avito-labs/internal/grpc/trip/get"
	"github.com/Yolanesso/avito-labs/internal/grpc/trip/positions"
)

type Service interface {
	create.Service
	get.Service
	finish.Service
}

type Server struct {
	pb.UnimplementedTripServiceServer
	create    *create.Handler
	get       *get.Handler
	finish    *finish.Handler
	positions *positions.Handler
}

func New(s Service, p positions.Service) *Server {
	return &Server{
		create: create.New(s), get: get.New(s),
		finish: finish.New(s), positions: positions.New(p),
	}
}

func (s *Server) CreateTrip(ctx context.Context, r *pb.CreateTripRequest) (*pb.Trip, error) {
	return s.create.CreateTrip(ctx, r)
}

func (s *Server) GetTrip(ctx context.Context, r *pb.GetTripRequest) (*pb.Trip, error) {
	return s.get.GetTrip(ctx, r)
}

func (s *Server) FinishTrip(ctx context.Context, r *pb.FinishTripRequest) (*pb.Trip, error) {
	return s.finish.FinishTrip(ctx, r)
}

func (s *Server) AddPosition(ctx context.Context, r *pb.AddPositionRequest) (*pb.Position, error) {
	return s.positions.AddPosition(ctx, r)
}

func (s *Server) ListPositions(ctx context.Context, r *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	return s.positions.ListPositions(ctx, r)
}
