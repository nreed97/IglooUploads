# =============================================================================
# IglooUploads Dockerfile
# =============================================================================
# Multi-stage build with native SSL support via Let's Encrypt/Certbot
#
# Build: docker build -t igloo-uploads .
# Run:   docker-compose up -d
# =============================================================================

# -----------------------------------------------------------------------------
# Stage 1: Build the Go binary
# -----------------------------------------------------------------------------
FROM golang:1.21-alpine AS builder

# Install ca-certificates for HTTPS support and git for go mod
RUN apk add --no-cache ca-certificates git

# Set working directory
WORKDIR /build

# Copy go mod files
COPY go.mod go.sum* ./

# Download dependencies
RUN go mod download

# Copy source code
COPY *.go ./

# Build the binary
# CGO_ENABLED=0: Static binary with no C dependencies
# -ldflags="-s -w": Strip debug info for smaller binary
# -trimpath: Remove file system paths from binary
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -trimpath \
    -o igloo-uploads .

# -----------------------------------------------------------------------------
# Stage 2: Create runtime image with SSL support
# -----------------------------------------------------------------------------
FROM alpine:3.19

# Add labels for container metadata
LABEL org.opencontainers.image.title="IglooUploads"
LABEL org.opencontainers.image.description="File upload server with DigitalOcean Spaces storage and SSL"
LABEL org.opencontainers.image.source="https://github.com/yourusername/IglooUploads"

# Install ca-certificates for HTTPS
RUN apk add --no-cache ca-certificates

# Set working directory
WORKDIR /app

# Create directories for certbot webroot and certificates
RUN mkdir -p /var/www/certbot /etc/letsencrypt

# Copy the binary from builder stage
COPY --from=builder /build/igloo-uploads /app/igloo-uploads

# Environment variables with sensible defaults
ENV HTTP_PORT=80 \
    HTTPS_PORT=443 \
    SSL_ENABLED=true \
    SSL_CERT_FILE=/etc/letsencrypt/live/domain/fullchain.pem \
    SSL_KEY_FILE=/etc/letsencrypt/live/domain/privkey.pem

# Expose ports (80 for ACME challenges, 443 for HTTPS)
EXPOSE 80 443

# Health check via HTTP (always available for ACME)
HEALTHCHECK --interval=30s --timeout=3s --start-period=30s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:80/health || exit 1

# Run the server
ENTRYPOINT ["/app/igloo-uploads"]
