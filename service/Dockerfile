# HealthCorp Demo Service
# Multi-stage build for minimal final image

FROM golang:1.25-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /build/healthcorp-service .

# Final image
FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -u 1000 healthcorp

COPY --from=builder /build/healthcorp-service /usr/local/bin/
COPY .env.demo /app/.env.demo

WORKDIR /app
USER healthcorp

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/healthcorp-service"]
