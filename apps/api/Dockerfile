# syntax=docker/dockerfile:1
FROM golang:alpine AS builder

WORKDIR /src
RUN apk add --no-cache ca-certificates tzdata

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/pulseops-api ./apps/api

FROM alpine:3.21

RUN apk add --no-cache ca-certificates wget \
    && addgroup -g 10001 -S pulseops \
    && adduser -u 10001 -S -G pulseops pulseops

WORKDIR /app
COPY --from=builder /out/pulseops-api /app/pulseops-api

USER pulseops:pulseops
EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/health || exit 1

ENTRYPOINT ["/app/pulseops-api"]
