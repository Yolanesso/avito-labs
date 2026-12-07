package grpcserver

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"go.uber.org/goleak"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	pb "github.com/Yolanesso/avito-labs/internal/generated/trip/v1"
)

type testService struct {
	pb.UnimplementedTripServiceServer
	entered      chan struct{}
	release      chan struct{}
	panicRequest bool
}

func (s *testService) GetTrip(ctx context.Context, r *pb.GetTripRequest) (*pb.Trip, error) {
	if s.panicRequest {
		panic("secret panic details")
	}
	close(s.entered)
	select {
	case <-s.release:
		return &pb.Trip{Id: r.TripId}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func startServer(t *testing.T, service pb.TripServiceServer) (*Server, *grpc.ClientConn) {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), service)
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		if err := <-serveDone; err != nil {
			t.Error(err)
		}
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	return server, conn
}

func TestHealthReflectionAndRecover(t *testing.T) {
	t.Cleanup(func() { goleak.VerifyNone(t) })
	_, conn := startServer(t, &testService{panicRequest: true})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	health, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{Service: pb.TripService_ServiceDesc.ServiceName})
	if err != nil || health.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatal(health, err)
	}
	stream, err := reflectionpb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&reflectionpb.ServerReflectionRequest{MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{ListServices: ""}}); err != nil {
		t.Fatal(err)
	}
	response, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range response.GetListServicesResponse().GetService() {
		if s.Name == pb.TripService_ServiceDesc.ServiceName {
			found = true
		}
	}
	if !found {
		t.Fatal("TripService missing from reflection")
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	// Drain the reflection stream before graceful shutdown.
	for {
		if _, err := stream.Recv(); err != nil {
			break
		}
	}
	_, err = pb.NewTripServiceClient(conn).GetTrip(ctx, &pb.GetTripRequest{TripId: "test"})
	if status.Code(err) != codes.Internal || status.Convert(err).Message() != "internal server error" {
		t.Fatal(err)
	}
}

func TestGracefulStopDrainsRequest(t *testing.T) {
	t.Cleanup(func() { goleak.VerifyNone(t) })
	service := &testService{entered: make(chan struct{}), release: make(chan struct{})}
	server, conn := startServer(t, service)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	response := make(chan error, 1)
	go func() {
		_, err := pb.NewTripServiceClient(conn).GetTrip(ctx, &pb.GetTripRequest{TripId: "test"})
		response <- err
	}()
	<-service.entered
	shutdown := make(chan error, 1)
	go func() { shutdown <- server.Shutdown(ctx) }()
	select {
	case err := <-shutdown:
		t.Fatalf("shutdown returned before request finished: %v", err)
	default:
	}
	close(service.release)
	if err := <-response; err != nil {
		t.Fatal(err)
	}
	if err := <-shutdown; err != nil {
		t.Fatal(err)
	}
}
