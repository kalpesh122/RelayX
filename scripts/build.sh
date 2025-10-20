#!/bin/bash
set -e

# Build script for RelayX
# Usage: ./scripts/build.sh [target]

VERSION=${VERSION:-"dev"}
COMMIT=${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo "unknown")}
BUILD_TIME=${BUILD_TIME:-$(date -u +"%Y-%m-%dT%H:%M:%SZ")}

# Build flags
LDFLAGS="-X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildTime=${BUILD_TIME}"

echo "🔨 Building RelayX..."
echo "Version: ${VERSION}"
echo "Commit: ${COMMIT}"
echo "Build Time: ${BUILD_TIME}"

# Create bin directory
mkdir -p bin

case "${1:-all}" in
  "api"|"main")
    echo "Building API server..."
    CGO_ENABLED=0 go build -ldflags "${LDFLAGS}" -o bin/relayx ./cmd/relayx
    ;;
  "cli")
    echo "Building CLI..."
    CGO_ENABLED=0 go build -ldflags "${LDFLAGS}" -o bin/relayx-cli ./cmd/relayx-cli
    ;;
  "all"|*)
    echo "Building all binaries..."
    CGO_ENABLED=0 go build -ldflags "${LDFLAGS}" -o bin/relayx ./cmd/relayx
    CGO_ENABLED=0 go build -ldflags "${LDFLAGS}" -o bin/relayx-cli ./cmd/relayx-cli
    ;;
esac

echo "✅ Build complete!"
ls -la bin/