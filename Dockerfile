# Build frontend
FROM node:22-alpine AS frontend-builder
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Build backend
FROM golang:1.26-alpine AS backend-builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Copy frontend build artifacts to embed
COPY --from=frontend-builder /app/web/dist ./web/dist
# CGO_ENABLED=0 for static binary, support multi-arch
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o dupscan .

# Final stage
FROM alpine:latest
WORKDIR /app
# Install basic dependencies (ca-certificates for HTTPS)
RUN apk --no-cache add ca-certificates tzdata
COPY --from=backend-builder /app/dupscan .

# Create data directories
RUN mkdir -p data logs && chmod 755 data logs

# Expose port
EXPOSE 8080

# Run
CMD ["./dupscan"]
