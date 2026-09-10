# Multi-stage build for the gateway. Build from the repo root:
#   docker build -f cmd/gateway/Dockerfile -t ad-gateway .

# Stage 1: compile a static Linux binary with the full Go toolchain.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download            # cached layer: only re-runs when deps change
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gateway ./cmd/gateway

# Stage 2: copy only the binary into a tiny image (no compiler, no shell).
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/gateway /gateway
ENV PORT=8080
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/gateway"]
