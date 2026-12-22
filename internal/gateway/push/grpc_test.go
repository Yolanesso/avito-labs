package push

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/Yolanesso/avito-labs/internal/generated/push/v1"
)

func TestGRPCPositionRequest(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			client, err := NewGRPC("localhost:1", time.Second, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			conn := client.conn
			rpc := NewMockpushRPC(gomock.NewController(t))
			client.client = rpc
			driver, trip := uuid.New(), uuid.New()
			ids := make(map[string]bool)
			rpc.EXPECT().SendPush(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, request *pb.SendPushRequest, _ ...grpc.CallOption) (*pb.SendPushResponse, error) {
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > time.Second {
					t.Fatal("missing call timeout")
				}
				if request.RecipientId != driver.String() || request.Kind != pb.PushKind_PUSH_KIND_REQUEST_POSITION || request.Data["trip_id"] != trip.String() {
					t.Fatal(request)
				}
				if _, err := uuid.Parse(request.RequestId); err != nil || ids[request.RequestId] {
					t.Fatal("request_id must be a fresh UUID")
				}
				ids[request.RequestId] = true
				return &pb.SendPushResponse{}, status.Error(code, "test")
			}).Times(2)
			for range 2 {
				if err := client.RequestPosition(context.Background(), driver, trip); status.Code(err) != code {
					t.Fatal(err)
				}
				if client.conn != conn {
					t.Fatal("connection not reused")
				}
			}
		})
	}
}

func TestGRPCRequestTimeout(t *testing.T) {
	client, err := NewGRPC("localhost:1", time.Millisecond, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	rpc := NewMockpushRPC(gomock.NewController(t))
	client.client = rpc
	rpc.EXPECT().SendPush(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ *pb.SendPushRequest, _ ...grpc.CallOption) (*pb.SendPushResponse, error) {
		<-ctx.Done()
		return nil, status.FromContextError(ctx.Err()).Err()
	})
	if err := client.RequestPosition(context.Background(), uuid.New(), uuid.New()); status.Code(err) != codes.DeadlineExceeded {
		t.Fatal(err)
	}
}
