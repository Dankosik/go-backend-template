# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
ENV GOWORK=off GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY internal/ ./internal/
ARG SERVICE
ARG CMD=${SERVICE}
COPY services/${SERVICE}/ ./services/${SERVICE}/
ARG TARGETOS TARGETARCH
RUN --network=none --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -mod=readonly -trimpath -buildvcs=false -o /out/service "./services/$SERVICE/cmd/$CMD"

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/service /service
USER 65532:65532
ENTRYPOINT ["/service"]
