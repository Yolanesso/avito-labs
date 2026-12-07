package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/Yolanesso/avito-labs/internal/config"
	"github.com/Yolanesso/avito-labs/internal/consumer/tripcommands"
	"github.com/Yolanesso/avito-labs/internal/database"
	"github.com/Yolanesso/avito-labs/internal/gateway/events"
	"github.com/Yolanesso/avito-labs/internal/gateway/push"
	grpcserver "github.com/Yolanesso/avito-labs/internal/grpc"
	grpctrip "github.com/Yolanesso/avito-labs/internal/grpc/trip"
	"github.com/Yolanesso/avito-labs/internal/httpserver"
	positionhttp "github.com/Yolanesso/avito-labs/internal/httpserver/trip/positions"
	"github.com/Yolanesso/avito-labs/internal/infra/kafka"
	"github.com/Yolanesso/avito-labs/internal/infra/telemetry"
	"github.com/Yolanesso/avito-labs/internal/repository"
	"github.com/Yolanesso/avito-labs/internal/service"
	"github.com/Yolanesso/avito-labs/internal/txmanager"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
	positionusecase "github.com/Yolanesso/avito-labs/internal/usecase/trip/positions"
	positionworker "github.com/Yolanesso/avito-labs/internal/worker/positions"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger, err := telemetry.NewLogger(cfg.LogLevel)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}
	slog.SetDefault(logger)

	// Один бюджет на все этапы остановки, включая выгрузку телеметрии.
	var shutdownDeadline time.Time
	shutdown := func() (context.Context, context.CancelFunc) {
		if shutdownDeadline.IsZero() {
			shutdownDeadline = time.Now().Add(cfg.ShutdownTimeout)
		}
		return context.WithDeadline(context.Background(), shutdownDeadline)
	}

	shutdownTracing, err := telemetry.InitTracing(context.Background())
	if err != nil {
		return fmt.Errorf("init tracing: %w", err)
	}
	defer func() {
		ctx, cancel := shutdown()
		defer cancel()
		if err := shutdownTracing(ctx); err != nil {
			logger.Error("shutdown tracing", "error", err)
		}
	}()

	shutdownMetrics, err := telemetry.InitMetrics(context.Background())
	if err != nil {
		return fmt.Errorf("init metrics: %w", err)
	}
	defer func() {
		ctx, cancel := shutdown()
		defer cancel()
		if err := shutdownMetrics(ctx); err != nil {
			logger.Error("shutdown metrics", "error", err)
		}
	}()

	connectContext, cancelConnect := context.WithTimeout(
		context.Background(),
		cfg.Database.ConnectTimeout,
	)

	pool, err := database.NewPool(connectContext, cfg.Database)
	cancelConnect()
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	logger.Info("connected to PostgreSQL")

	tripRepository := repository.NewTripRepository(
		pool,
		cfg.Database.QueryTimeout,
	)
	transactionManager := txmanager.New(pool)
	tripService := service.NewTripService(
		tripRepository,
		transactionManager,
	)

	tripMetrics, err := telemetry.NewTripMetrics(logger)
	if err != nil {
		return fmt.Errorf("init trip metrics: %w", err)
	}
	tripService.SetMetrics(tripMetrics)
	activeRegistration, err := tripMetrics.ObserveActive(tripRepository)
	if err != nil {
		return fmt.Errorf("observe active trips: %w", err)
	}
	defer func() {
		if err := activeRegistration.Unregister(); err != nil {
			logger.Error("unregister active trips metric", "error", err)
		}
	}()

	eventMetrics, err := telemetry.NewEventMetrics()
	if err != nil {
		return fmt.Errorf("init event metrics: %w", err)
	}
	publisher, err := kafka.NewPublisher(cfg.Broker, eventMetrics)
	if err != nil {
		return err
	}
	defer publisher.Close()
	tripService.SetEvents(events.New(publisher, eventMetrics, logger, cfg.Broker.EventsTopic))
	lagRegistration, err := eventMetrics.ObserveLag(publisher)
	if err != nil {
		return err
	}
	defer func() {
		if err := lagRegistration.Unregister(); err != nil {
			logger.Error("unregister consumer lag", "error", err)
		}
	}()
	commandHandler := tripcommands.New(create.New(tripRepository, transactionManager, tripMetrics),
		tripRepository, publisher, eventMetrics, logger, cfg.Broker.DLQTopic, cfg.Broker.ProcessTimeout)
	consumer := kafka.NewConsumer(cfg.Broker, commandHandler, logger)

	pushClient, err := newPushClient(cfg.Positions, logger)
	if err != nil {
		return fmt.Errorf("init push client: %w", err)
	}
	defer pushClient.Close()
	positionMetrics, err := telemetry.NewPositionMetrics()
	if err != nil {
		return fmt.Errorf("init position metrics: %w", err)
	}
	ticker := positionworker.NewTicker(cfg.Positions.CheckInterval)
	defer ticker.Stop()
	positions := positionworker.New(positionworker.Config{
		StaleAfter: cfg.Positions.StaleAfter, Workers: cfg.Positions.Workers,
		QueueSize: cfg.Positions.QueueSize, RequestTimeout: cfg.Positions.RequestTimeout,
		BatchSize: cfg.Positions.BatchSize, RequestInterval: cfg.Positions.RequestInterval,
	}, tripRepository, pushClient, positionMetrics, logger,
		ticker)
	registration, err := positionMetrics.ObservePool(positions.Stats)
	if err != nil {
		return err
	}
	defer func() {
		if err := registration.Unregister(); err != nil {
			logger.Error("unregister position metrics", "error", err)
		}
	}()
	positionUseCase := positionusecase.New(tripRepository, transactionManager, positions, positionMetrics)
	grpcServer, err := grpcserver.New(logger, grpctrip.New(tripService, positionUseCase))
	if err != nil {
		return err
	}
	listenCtx, cancelListen := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	listener, err := (&net.ListenConfig{}).Listen(listenCtx, "tcp", cfg.GRPCAddr)
	cancelListen()
	if err != nil {
		return fmt.Errorf("listen gRPC: %w", err)
	}
	defer listener.Close()

	handler := httpserver.NewHandler(
		pool.Ping,
		cfg.Database.QueryTimeout,
		tripService,
	)
	handler.SetPositions(positionhttp.New(
		positionUseCase,
		time.Now,
	))
	server := httpserver.New(cfg.HTTPAddr, handler, logger, httpserver.Timeouts{
		ReadTimeout: cfg.HTTPTimeouts.ReadTimeout, ReadHeaderTimeout: cfg.HTTPTimeouts.ReadHeaderTimeout,
		WriteTimeout: cfg.HTTPTimeouts.WriteTimeout, IdleTimeout: cfg.HTTPTimeouts.IdleTimeout,
	})

	positions.Start(context.Background())
	consumer.Start(context.Background())
	serverErrors := make(chan error, 2)
	go func() {
		logger.Info("trip-service listening", "addr", cfg.HTTPAddr)
		serverErrors <- server.ListenAndServe()
	}()
	go func() {
		logger.Info("gRPC server listening", "addr", cfg.GRPCAddr)
		serverErrors <- grpcServer.Serve(listener)
	}()

	signalContext, stop := signal.NotifyContext(
		context.Background(),
		syscall.SIGINT,
		syscall.SIGTERM,
	)
	defer stop()

	var serverErr error
	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			serverErr = fmt.Errorf("server: %w", err)
		}

	case <-signalContext.Done():
		logger.Info("shutdown signal received")
	}

	shutdownContext, cancelShutdown := shutdown()
	defer cancelShutdown()
	// Stop both transports before draining background components and closing clients.
	serverErr = errors.Join(serverErr, shutdownTransports(shutdownContext, server, grpcServer, logger))
	if err := consumer.Shutdown(shutdownContext); err != nil {
		logger.Error("consumer shutdown deadline exceeded", "error", err)
		serverErr = errors.Join(serverErr, err)
	}
	if err := positions.Shutdown(shutdownContext); err != nil {
		logger.Error("position shutdown deadline exceeded", "error", err)
		serverErr = errors.Join(serverErr, err)
	}

	logger.Info("trip-service stopped")
	return serverErr
}

func shutdownTransports(ctx context.Context, server *http.Server, grpcServer *grpcserver.Server, logger *slog.Logger) error {
	var wg sync.WaitGroup
	shutdownErrors := make(chan error, 2)
	wg.Go(func() {
		if err := server.Shutdown(ctx); err != nil {
			logger.Error("HTTP shutdown deadline exceeded", "error", err)
			shutdownErrors <- err
			if closeErr := server.Close(); closeErr != nil {
				logger.Error("force close HTTP server", "error", closeErr)
			}
		}
	})
	wg.Go(func() {
		if err := grpcServer.Shutdown(ctx); err != nil {
			logger.Error("gRPC shutdown deadline exceeded", "error", err)
			shutdownErrors <- err
		}
	})
	wg.Wait()
	close(shutdownErrors)
	var result error
	for err := range shutdownErrors {
		result = errors.Join(result, err)
	}
	return result
}

type pushGateway interface {
	RequestPosition(context.Context, uuid.UUID, uuid.UUID) error
	Close()
}

func newPushClient(cfg config.PositionsConfig, logger *slog.Logger) (pushGateway, error) {
	if cfg.PushTransport == "http" {
		return push.New(cfg.PushHTTPURL, cfg.RequestTimeout)
	}
	return push.NewGRPC(cfg.PushGRPCAddr, cfg.RequestTimeout, logger)
}
