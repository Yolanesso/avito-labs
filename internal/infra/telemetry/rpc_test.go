package telemetry

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestRPCPropagation(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	ctx, parent := provider.Tracer("test").Start(context.Background(), "parent")
	interceptors, err := ServerInterceptors(slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	client, err := ClientInterceptor()
	if err != nil {
		t.Fatal(err)
	}
	method := "/tripgo.push.v1.PushService/SendPush"
	err = client(ctx, method, nil, nil, nil, func(outCtx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		md, _ := metadata.FromOutgoingContext(outCtx)
		if md.Get("traceparent") == nil {
			t.Fatal("traceparent not injected")
		}
		incoming := metadata.NewIncomingContext(context.Background(), md)
		info := &grpc.UnaryServerInfo{FullMethod: method}
		var next grpc.UnaryHandler = func(serverCtx context.Context, _ any) (any, error) {
			got := trace.SpanContextFromContext(serverCtx)
			if got.TraceID() != parent.SpanContext().TraceID() || got.SpanID() == parent.SpanContext().SpanID() {
				t.Fatal("server trace not continued")
			}
			return nil, status.Error(codes.ResourceExhausted, "busy")
		}
		for i := len(interceptors) - 1; i >= 0; i-- {
			interceptor, handler := interceptors[i], next
			next = func(serverCtx context.Context, req any) (any, error) {
				return interceptor(serverCtx, req, info, handler)
			}
		}
		_, err := next(incoming, nil)
		return err
	})
	parent.End()
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatal(err)
	}
	if len(recorder.Ended()) != 3 {
		t.Fatalf("spans = %d, want parent + client + server", len(recorder.Ended()))
	}
	carrier := metadataCarrier(metadata.MD{})
	propagation.TraceContext{}.Inject(ctx, carrier)
	if len(carrier.Keys()) != 1 || carrier.Get("unknown") != "" {
		t.Fatal(carrier)
	}
}
