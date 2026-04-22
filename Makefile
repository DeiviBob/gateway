# Makefile — solo esto
.PHONY: run build test tidy infra docker-build docker-up docker-down docker-logs

run:
	go run ./cmd/gateway

build:
	go build -o bin/gateway ./cmd/gateway

test:
	go test ./...

tidy:
	go mod tidy

infra:
	docker-compose up -d postgres redis

docker-build:
	docker-compose build --no-cache gateway

docker-up:
	docker-compose up -d

docker-down:
	docker-compose down

docker-logs:
	docker-compose logs -f gateway

# Database migrations
migrate-up:
	goose -dir internal/db/migrations postgres "$(shell grep POSTGRES_DSN .env | cut -d= -f2)" up

migrate-down:
	goose -dir internal/db/migrations postgres "$(shell grep POSTGRES_DSN .env | cut -d= -f2)" down

migrate-status:
	goose -dir internal/db/migrations postgres "$(shell grep POSTGRES_DSN .env | cut -d= -f2)" status

migrate-create:
	@read -p "Migration name: " name; \
	goose -dir internal/db/migrations create $$name sql

# Testing
test:
	go test ./...

test-v:
	go test ./... -v

test-cover:
	go test ./... -coverprofile=coverage.out
	go tool cover -func=coverage.out

test-cover-html:
	go test ./... -coverprofile=coverage.out
	go tool cover -html=coverage.out -o coverage.html
	open coverage.html

test-race:
	go test ./... -race