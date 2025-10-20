# Build stage
FROM golang:1.22-alpine AS build

WORKDIR /src

# Install dependencies for CGO if needed (for some database drivers)
RUN apk add --no-cache git ca-certificates tzdata

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the binary with optimizations
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags "-s -w -X main.version=$(git describe --tags --always --dirty)" \
    -o /out/relayx ./cmd/relayx

# Runtime stage
FROM gcr.io/distroless/base-debian12

# Copy timezone data
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo

# Copy SSL certificates
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

# Copy the binary
COPY --from=build /out/relayx /app/relayx

# Use non-root user
USER nonroot:nonroot

WORKDIR /app

# Health check
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/app/relayx", "--health-check"]

ENTRYPOINT ["/app/relayx"]
CMD ["--role=api"]