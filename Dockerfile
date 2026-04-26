# syntax=docker/dockerfile:1.7

# --- builder ----------------------------------------------------------------
FROM golang:1.26-alpine AS builder

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown

RUN apk add --no-cache git ca-certificates tzdata

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

ENV CGO_ENABLED=0
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build \
        -trimpath \
        -ldflags "-s -w \
            -X github.com/ark4ne/aerodis/internal/server.Version=${VERSION} \
            -X github.com/ark4ne/aerodis/internal/server.Commit=${COMMIT} \
            -X github.com/ark4ne/aerodis/internal/server.BuildDate=${BUILD_DATE}" \
        -o /out/aerodis \
        ./cmd/aerodis

# --- runtime ----------------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /out/aerodis /usr/local/bin/aerodis
COPY configs/aerodis.example.yaml /etc/aerodis/aerodis.yaml

EXPOSE 6379 9121

USER nonroot:nonroot

ENTRYPOINT ["/usr/local/bin/aerodis"]
CMD ["--config", "/etc/aerodis/aerodis.yaml"]
