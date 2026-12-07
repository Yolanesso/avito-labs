package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type metadataCarrier metadata.MD

func (c metadataCarrier) Get(key string) string {
	values := metadata.MD(c).Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
func (c metadataCarrier) Set(key, value string) { metadata.MD(c).Set(key, value) }
func (c metadataCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for key := range c {
		keys = append(keys, key)
	}
	return keys
}

func ServerInterceptors(logger *slog.Logger) ([]grpc.UnaryServerInterceptor, error) {
	duration, err := otel.Meter("tripgo/grpc").Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("init rpc server duration: %w", err)
	}
	tracing := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		ctx = propagation.TraceContext{}.Extract(ctx, metadataCarrier(md))
		ctx, span := otel.Tracer("tripgo/grpc").Start(ctx, info.FullMethod, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		result, err := next(ctx, req)
		recordRPCSpan(span, err)
		return result, err
	}
	metrics := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		start := time.Now()
		result, err := next(ctx, req)
		duration.Record(ctx, time.Since(start).Seconds(), rpcAttributes(info.FullMethod, err))
		return result, err
	}
	logging := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		result, err := next(ctx, req)
		if status.Code(err) == codes.Internal {
			logger.ErrorContext(ctx, "gRPC request failed", "rpc.method", info.FullMethod, "error", err)
		} else {
			logger.DebugContext(ctx, "gRPC request", "rpc.method", info.FullMethod, "rpc.grpc.status_code", status.Code(err).String())
		}
		return result, err
	}
	recovery := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (result any, err error) {
		defer func() {
			if value := recover(); value != nil {
				// Logging interceptor records the error once, including the stack.
				err = &rpcPanic{message: fmt.Sprintf("panic: %v\n%s", value, debug.Stack())}
			}
		}()
		return next(ctx, req)
	}
	return []grpc.UnaryServerInterceptor{tracing, metrics, logging, recovery}, nil
}

type rpcPanic struct{ message string }

func (e *rpcPanic) Error() string { return e.message }
func (e *rpcPanic) GRPCStatus() *status.Status {
	return status.New(codes.Internal, "internal server error")
}

func ClientInterceptor() (grpc.UnaryClientInterceptor, error) {
	duration, err := otel.Meter("tripgo/grpc").Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("init rpc client duration: %w", err)
	}
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		ctx, span := otel.Tracer("tripgo/grpc").Start(ctx, method, trace.WithSpanKind(trace.SpanKindClient))
		defer span.End()
		md, _ := metadata.FromOutgoingContext(ctx)
		md = md.Copy()
		propagation.TraceContext{}.Inject(ctx, metadataCarrier(md))
		ctx = metadata.NewOutgoingContext(ctx, md)
		start := time.Now()
		err := invoke(ctx, method, req, reply, cc, opts...)
		duration.Record(ctx, time.Since(start).Seconds(), rpcAttributes(method, err))
		recordRPCSpan(span, err)
		return err
	}, nil
}

func rpcAttributes(method string, err error) metric.RecordOption {
	return metric.WithAttributes(attribute.String("rpc.method", method), attribute.Int("rpc.grpc.status_code", int(status.Code(err))))
}

func recordRPCSpan(span trace.Span, err error) {
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(status.Code(err))))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, status.Code(err).String())
	}
}
