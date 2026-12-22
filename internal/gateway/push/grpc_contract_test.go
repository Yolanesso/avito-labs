//go:generate go tool mockgen -source=grpc_contract_test.go -destination=grpc_mocks_test.go -package=push

package push

import (
	"context"

	"google.golang.org/grpc"

	pb "github.com/Yolanesso/avito-labs/internal/generated/push/v1"
)

type pushRPC interface {
	SendPush(context.Context, *pb.SendPushRequest, ...grpc.CallOption) (*pb.SendPushResponse, error)
}

var _ pushRPC = (*MockpushRPC)(nil)
