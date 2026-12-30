FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/prodashboard .

FROM alpine:3.23
RUN apk add --no-cache ca-certificates dmidecode smartmontools util-linux && mkdir /data
COPY --from=build /out/prodashboard /usr/local/bin/prodashboard
COPY LICENSE THIRD_PARTY_LICENSES.md /usr/share/licenses/prodashboard/
ENV DB_PATH=/data/metrics.db PRODASHBOARD_DOCKER=1
EXPOSE 3011
ENTRYPOINT ["/usr/local/bin/prodashboard"]
