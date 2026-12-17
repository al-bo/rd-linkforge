FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum go.work ./
COPY pkg/ pkg/
COPY internal/ internal/
COPY cmd/linkforged/ cmd/linkforged/

RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" \
    -o /out/linkforged ./cmd/linkforged

FROM scratch

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/linkforged /linkforged
USER 65532:65532
EXPOSE 6060 7070 8080
ENTRYPOINT ["/linkforged"]
