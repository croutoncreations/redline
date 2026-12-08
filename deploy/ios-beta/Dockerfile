FROM golang:1.26.10-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/redline-demo-broker ./cmd/redline-demo-broker
COPY internal ./internal
COPY mobile/core ./mobile/core
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o /out/broker ./cmd/redline-demo-broker

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/broker /broker
USER 65532:65532
EXPOSE 7447
# The Worker supplies the issuer seed as a runtime secret, never an image layer.
# Only its private container binding can reach this listener.
ENTRYPOINT ["/broker", "--container-listen", "--listen=0.0.0.0:7447", "--public-url=https://container", "--relay-url=https://redline-relay.croutonhq.com", "--trusted-proxies=0.0.0.0/0,::/0", "--max-sessions=8", "--lifetime=30m"]
