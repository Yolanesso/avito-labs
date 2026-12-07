package push

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pb "github.com/Yolanesso/avito-labs/internal/generated/push/v1"
	"github.com/Yolanesso/avito-labs/internal/infra/telemetry"
)

type GRPCClient struct {
	conn    *grpc.ClientConn
	client  pb.PushServiceClient
	timeout time.Duration
	logger  *slog.Logger
}

func NewGRPC(addr string, timeout time.Duration, logger *slog.Logger) (*GRPCClient, error) {
	if addr == "" || timeout <= 0 {
		return nil, fmt.Errorf("PUSH_GRPC_ADDR and positive PUSH_REQUEST_TIMEOUT are required")
	}
	interceptor, err := telemetry.ClientInterceptor()
	if err != nil {
		return nil, err
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(interceptor), grpc.WithDisableRetry())
	if err != nil {
		return nil, fmt.Errorf("create push gRPC client: %w", err)
	}
	return &GRPCClient{conn: conn, client: pb.NewPushServiceClient(conn), timeout: timeout, logger: logger}, nil
}

func (c *GRPCClient) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	_, err := c.client.SendPush(ctx, &pb.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: driverID.String(), Kind: pb.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": tripID.String()},
	})
	if err != nil {
		// The worker logs the failure itself; this Debug entry adds the distinct gRPC code.
		c.logger.DebugContext(ctx, "push gRPC failed", "rpc.grpc.status_code", status.Code(err).String())
		return fmt.Errorf("push gRPC %s: %w", status.Code(err), err)
	}
	return nil
}

func (c *GRPCClient) Close() {
	if err := c.conn.Close(); err != nil {
		c.logger.Error("close push gRPC connection", "error", err)
	}
}
