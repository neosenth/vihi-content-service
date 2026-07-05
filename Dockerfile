# Build stage
FROM golang:1.25.6-alpine3.23 AS builder

# Install build dependencies including FFmpeg
RUN apk add --no-cache \
    git \
    make \
    ca-certificates

WORKDIR /build

# Copy .netrc for private repository access
COPY .netrc /root/.netrc
RUN chmod 600 /root/.netrc    

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the application
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o server \
    ./cmd/server

# Migrate stage - get golang-migrate binary
FROM migrate/migrate:v4.19.1 AS migrate

# Runtime stage
FROM alpine:3.23

# Install runtime dependencies
RUN apk add --no-cache \
    ca-certificates \
    tzdata

# Create non-root user
RUN addgroup -g 1000 vihi && \
    adduser -D -u 1000 -G vihi vihi

WORKDIR /app

# Copy binary from builder
COPY --from=builder /build/server .

# Static assets served by the absorbed link domain (/public/*, favicon,
# .well-known fallbacks); the handler resolves them relative to the workdir.
COPY --from=builder /build/public ./public

# Copy migrations (one directory per absorbed domain database)
COPY --from=builder /build/migrations ./migrations
COPY --from=builder /build/migrations-video ./migrations-video
COPY --from=builder /build/migrations-interaction ./migrations-interaction
COPY --from=builder /build/migrations-link ./migrations-link
COPY --from=builder /build/migrations-feed ./migrations-feed

# Copy migrate binary
COPY --from=migrate /usr/local/bin/migrate /usr/local/bin/migrate

# Copy the all-domains migration runner (invoke via MIGRATION_COMMAND=/app/migrate-all.sh
# from the migrate init container; runs content migrations against the content DB
# and video migrations against the video DB)
COPY --from=builder /build/scripts/migrate-all.sh ./migrate-all.sh
RUN chmod 755 /app/migrate-all.sh

# Change ownership
RUN chown -R vihi:vihi /app

# Switch to non-root user
USER vihi

# Expose port
EXPOSE 8016

# Health check
HEALTHCHECK --interval=30s --timeout=10s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:8016/health || exit 1

# Run the application
CMD ["./server"]
