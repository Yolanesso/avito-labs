.PHONY: generate generate-mocks migrate migrate-down migrate-status run lint test test-integration

generate:
	go tool oapi-codegen --config oapi-codegen.yaml contracts/openapi/trip-service.openapi.yaml
	mkdir -p internal/generated
	protoc -I contracts/proto --plugin=protoc-gen-go="$$(go tool -n protoc-gen-go)" --plugin=protoc-gen-go-grpc="$$(go tool -n protoc-gen-go-grpc)" --go_out=internal/generated --go_opt=paths=source_relative --go_opt=Mpush/v1/push.proto=github.com/Yolanesso/avito-labs/internal/generated/push/v1 --go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative --go-grpc_opt=Mpush/v1/push.proto=github.com/Yolanesso/avito-labs/internal/generated/push/v1 contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto
	go generate ./internal/...

generate-mocks:
	go generate ./internal/...

migrate:
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; go tool goose -dir migrations postgres "$${DATABASE_URL}" up

migrate-down:
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; go tool goose -dir migrations postgres "$${DATABASE_URL}" down

migrate-status:
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; go tool goose -dir migrations postgres "$${DATABASE_URL}" status

run:
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; go run ./cmd/trip-service

lint:
	"$$(go env GOPATH)/bin/golangci-lint" run ./...

test:
	go test -race -cover ./...

test-integration:
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; go test -race -tags=integration ./...
