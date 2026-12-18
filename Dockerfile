FROM node:22-alpine@sha256:0a7108bf6c7bf5de370ffb1a3ed6be93d405b43ff159f681a8d18c0e2bc2e402 AS portal
WORKDIR /app
RUN chown node:node /app
USER node
COPY --chown=node:node portal/package*.json ./
RUN npm ci
COPY --chown=node:node portal/ .
RUN npm run build
FROM golang:1.26-alpine@sha256:27f2d3b83cfc5803c8078f8e730af0f7c431bf067afaec8f60a36fb763187cba AS go
WORKDIR /src
COPY runtime-go/ .
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags='-s -w' -o /gateway .
FROM alpine:3.23@sha256:ff7f0c727dd796aa36787bfcd9a64bf35a6ce72a73451b3359fde849b6703d63
RUN apk add --no-cache ca-certificates curl && mkdir /state /branding-uploads && chown 65532:65532 /state /branding-uploads
COPY --from=go /gateway /usr/local/bin/frothai-gateway
COPY --from=portal /app/out /portal
COPY config/ui /etc/frothai/ui
USER 65532:65532
EXPOSE 8080 8081
HEALTHCHECK --interval=10s --timeout=3s CMD curl --cacert "$GATEWAY_CA_FILE" -fsS https://localhost:8080/_froth/ready
CMD ["frothai-gateway"]
