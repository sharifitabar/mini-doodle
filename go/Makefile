.PHONY: build run test vet fmt fmt-check lint check sync-migrations

JAVA_MIGRATIONS := ../src/main/resources/db/migration
GO_MIGRATIONS   := internal/adapter/postgres/migrations

build:
	go build -o bin/minidoodle ./cmd/minidoodle

run:
	go run ./cmd/minidoodle

# The tests start PostgreSQL with Testcontainers. Docker must run.
test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

fmt-check:
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed for:"; gofmt -l .; exit 1; }

# Install golangci-lint v2 first: https://golangci-lint.run/welcome/install/
lint:
	golangci-lint run

check: fmt-check vet lint test

# Copy the Flyway files of the Java service. See ADR 0004.
sync-migrations:
	rm -f $(GO_MIGRATIONS)/*.sql
	cp $(JAVA_MIGRATIONS)/*.sql $(GO_MIGRATIONS)/
