# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/mediasync-agent ./cmd/mediasync-agent

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata

COPY --from=builder /out/mediasync-agent /usr/local/bin/mediasync-agent

ENTRYPOINT ["/usr/local/bin/mediasync-agent"]
CMD ["watch", "--config", "/config/config.yaml"]
