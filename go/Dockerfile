# Build from the repository root: docker build -f go/Dockerfile .
FROM golang:1.27-alpine AS build
WORKDIR /src

COPY go/go.mod go/go.sum ./
RUN go mod download

COPY go/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/minidoodle ./cmd/minidoodle

# A static binary needs no operating system packages. The image runs as a non-root user.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/minidoodle /minidoodle
EXPOSE 8082
USER nonroot:nonroot
ENTRYPOINT ["/minidoodle"]
