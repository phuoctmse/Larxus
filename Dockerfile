FROM --platform=$BUILDPLATFORM golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /larxus .

FROM scratch
LABEL org.opencontainers.image.source="https://github.com/phuoctmse/Larxus" \
      org.opencontainers.image.description="Compares how two container images behave" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /larxus /larxus
COPY LICENSE /LICENSE
ENTRYPOINT ["/larxus"]
