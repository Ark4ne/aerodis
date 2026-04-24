FROM golang:1.26-alpine

RUN apk add --no-cache git make bash docker-cli

# Outils dev
RUN go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.62.0 \
 && go install golang.org/x/tools/cmd/goimports@latest

WORKDIR /app