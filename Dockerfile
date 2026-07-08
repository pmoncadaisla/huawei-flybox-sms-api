FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
    -o /smsapi ./cmd/smsapi

FROM scratch
COPY --from=build /smsapi /smsapi
ENV GIN_MODE=release
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/smsapi"]
