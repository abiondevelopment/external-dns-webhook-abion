FROM --platform=$BUILDPLATFORM golang:1.27-alpine3.24 AS build_deps

RUN apk add --no-cache git

WORKDIR /workspace

COPY go.mod .
COPY go.sum .

RUN go mod download

FROM build_deps AS build

ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH

COPY . .

RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o external-dns-abion -ldflags "-w -extldflags '-static' -X main.Version=${VERSION}" .

FROM alpine:3.24

COPY --from=build /workspace/external-dns-abion /usr/local/bin/external-dns-abion

USER 20000:20000

ENTRYPOINT ["external-dns-abion"]