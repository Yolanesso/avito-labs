package grpcserver

import (
	"context"
	"fmt"
	"log/slog"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
	"github.com/Yolanesso/avito-labs/internal/infra/telemetry"
)

type Server struct {
	server *grpc.Server
	health *health.Server
}

func New(logger *slog.Logger, trips pb.TripServiceServer) (*Server, error) {
	interceptors, err := telemetry.ServerInterceptors(logger)
	if err != nil {
		return nil, err
	}
	server := grpc.NewServer(grpc.ChainUnaryInterceptor(interceptors...))
	pb.RegisterTripServiceServer(server, trips)
	healthServer := health.NewServer()
	healthpb.RegisterHealthServer(server, healthServer)
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthServer.SetServingStatus(pb.TripService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	reflection.Register(server)
	return &Server{server: server, health: healthServer}, nil
}

func (s *Server) Serve(listener net.Listener) error {
	if err := s.server.Serve(listener); err != nil {
		return fmt.Errorf("serve gRPC: %w", err)
	}
	return nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.health.Shutdown()
	done := make(chan struct{})
	go func() {
		s.server.GracefulStop()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		// Force-stop only after the common graceful shutdown budget expires.
		s.server.Stop()
		<-done
		return ctx.Err()
	}
}
