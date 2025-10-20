# Build stage
FROM golang:1.22-alpine AS builder

WORKDIR /app

# Install build dependencies
RUN apk add --no-cache git ca-certificates protobuf-dev

# Install protoc-gen-go
RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
RUN go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Generate protobuf code (if not already committed)
RUN protoc --go_out=. --go-grpc_out=. proto/trace/*.proto || true

# Build the application
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o trace-capture ./cmd/trace-capture

# Final stage
FROM gcr.io/distroless/static-debian12:nonroot

# Copy CA certificates
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

# Copy the binary
COPY --from=builder /app/trace-capture /trace-capture

# Use non-root user
USER nonroot:nonroot

# Expose gRPC port
EXPOSE 9090

# Run the application
ENTRYPOINT ["/trace-capture"]