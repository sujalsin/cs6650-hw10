# syntax=docker/dockerfile:1

FROM golang:1.22-alpine AS builder
WORKDIR /src

# Enable module mode and static builds.
ENV CGO_ENABLED=0 GOOS=linux GOARCH=amd64

COPY go.mod ./
COPY internal ./internal
COPY cmd ./cmd

RUN go build -ldflags='-s -w' -o /out/leader ./cmd/leader && \
    go build -ldflags='-s -w' -o /out/loadtester ./cmd/loadtester

FROM alpine:3.19
RUN adduser -D -u 10001 appuser
WORKDIR /app
COPY --from=builder /out/leader /usr/local/bin/leader
COPY --from=builder /out/loadtester /usr/local/bin/loadtester
EXPOSE 8080
USER appuser
ENTRYPOINT ["/usr/local/bin/leader"]
