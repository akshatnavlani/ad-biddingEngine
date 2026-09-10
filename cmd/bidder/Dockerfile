# Multi-stage build for a bidder. All 4 bidders use this one image; the
# BIDDER_STRATEGY environment variable picks the behaviour. Build from the
# repo root:
#   docker build -f cmd/bidder/Dockerfile -t ad-bidder .

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bidder ./cmd/bidder

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/bidder /bidder
ENV PORT=50051
EXPOSE 50051
USER nonroot
ENTRYPOINT ["/bidder"]
