# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false -ldflags='-s -w' -o /exposuremap ./cmd/exposuremap

FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
COPY LICENSE /usr/share/licenses/exposuremap/LICENSE
COPY --from=build /exposuremap /usr/local/bin/exposuremap
USER 65532:65532
WORKDIR /work
ENTRYPOINT ["exposuremap"]
