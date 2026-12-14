# syntax=docker/dockerfile:1
# Builds any SkyGrid binary. Run from the repository root:
#   docker build -f deploy/Dockerfile --build-arg SERVICE=coordinator -t skygrid-coordinator:dev .
# Multi-arch: docker buildx build --platform linux/amd64,linux/arm64 ...

ARG GO_VERSION=1.27.3

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION} AS build
ARG SERVICE
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src

# Download modules first so they are cached across source changes.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
RUN test -n "$SERVICE" || (echo "build arg SERVICE is required (coordinator|recovery|simulator|checker|seed|ops)" && exit 1)
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/${SERVICE}

FROM gcr.io/distroless/static:nonroot
WORKDIR /app
COPY --from=build /out/app /app/app
COPY config/ /app/config/
USER nonroot:nonroot
# coordinator listens here; the other binaries ignore it.
EXPOSE 8080
ENTRYPOINT ["/app/app"]
