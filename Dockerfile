# syntax=docker/dockerfile:1

# The build stage runs on the builder's own architecture and cross-compiles,
# so multi-architecture images need no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/meshalerts ./cmd/meshalerts \
    && mkdir /out/data

# No shell, no package manager; CA certificates included. The time-zone
# database is compiled into the binary.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/meshalerts /meshalerts
# The state directory must be writable by the unprivileged user; a named
# volume mounted here inherits this ownership.
COPY --from=build --chown=65532:65532 /out/data /data
ENV MESHALERTS_DB=/data/meshalerts.db
VOLUME /data
USER 65532:65532
HEALTHCHECK --interval=5m --timeout=10s --start-period=2m --retries=2 CMD ["/meshalerts", "-healthcheck"]
ENTRYPOINT ["/meshalerts"]
