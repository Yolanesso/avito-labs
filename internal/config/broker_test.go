package config

import (
	"strings"
	"testing"
)

const brokersEnv = "BROKER_BROKERS"

func brokerEnv(t *testing.T) {
	t.Helper()
	for key, value := range map[string]string{
		brokersEnv:          "localhost:19092, localhost:29092",
		"TRIP_EVENTS_TOPIC": "trip.events.v1", "TRIP_COMMANDS_TOPIC": "trip.commands.v1",
		"TRIP_COMMANDS_DLQ_TOPIC": "trip.commands.v1.dlq", "CONSUMER_GROUP": "trip-service",
		"BROKER_REQUEST_TIMEOUT": "3s", "CONSUMER_RECONNECT_INTERVAL": "1s", "CONSUMER_REBALANCE_TIMEOUT": "5m",
		"CONSUMER_PROCESS_TIMEOUT": "5s", "CONSUMER_WORKERS": "4", "CONSUMER_BATCH_SIZE": "16",
	} {
		t.Setenv(key, value)
	}
}

func TestBrokerConfig(t *testing.T) {
	brokerEnv(t)
	cfg, err := loadBroker()
	if err != nil || len(cfg.Brokers) != 2 || cfg.Brokers[1] != "localhost:29092" || cfg.Workers != 4 {
		t.Fatal(cfg, err)
	}
	for _, tc := range []struct{ key, value string }{
		{brokersEnv, ""},
		{brokersEnv, "localhost:9092,"},
		{"TRIP_EVENTS_TOPIC", ""},
		{"CONSUMER_GROUP", ""},
		{"BROKER_REQUEST_TIMEOUT", "0s"},
		{"CONSUMER_RECONNECT_INTERVAL", "oops"},
		{"CONSUMER_REBALANCE_TIMEOUT", "1s"},
		{"CONSUMER_PROCESS_TIMEOUT", "-1s"},
		{"CONSUMER_WORKERS", "0"},
		{"CONSUMER_BATCH_SIZE", "invalid"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := loadBroker(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("want %s error, got %v", tc.key, err)
			}
		})
	}
	t.Setenv("TRIP_EVENTS_TOPIC", "trip.commands.v1")
	if _, err := loadBroker(); err == nil {
		t.Fatal("identical topics accepted")
	}
}

func TestPushTransport(t *testing.T) {
	t.Setenv("PUSH_TRANSPORT", "grpc")
	t.Setenv("PUSH_HTTP_URL", "")
	if cfg, err := loadPositions(); err != nil || cfg.PushTransport != "grpc" {
		t.Fatal(cfg, err)
	}
	t.Setenv("PUSH_TRANSPORT", "http")
	if _, err := loadPositions(); err == nil {
		t.Fatal("HTTP URL not required")
	}
	t.Setenv("PUSH_HTTP_URL", "http://localhost:8090")
	if _, err := loadPositions(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PUSH_TRANSPORT", "unknown")
	if _, err := loadPositions(); err == nil {
		t.Fatal("unknown transport accepted")
	}
}
