ARG RUNTIME_BASE
    FROM golang:1.26-alpine@sha256:27f2d3b83cfc5803c8078f8e730af0f7c431bf067afaec8f60a36fb763187cba AS build
    WORKDIR /src
    COPY runtime-go/ ./
    RUN go test -mod=readonly ./... && go vet -mod=readonly ./... && CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags='-s -w' -o /gateway .
    FROM ${RUNTIME_BASE}
    COPY --from=build --chown=65532:65532 /gateway /usr/local/bin/frothai-gateway
    