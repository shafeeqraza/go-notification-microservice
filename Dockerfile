FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV CGO_ENABLED=0
RUN go build -trimpath -ldflags="-s -w" -o /out/api . && \
    go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM scratch AS base
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
WORKDIR /work
USER 10001:10001

FROM base AS tools
COPY --from=build /out/ /bin/

FROM base AS api
COPY --from=build /out/api /bin/api
ENTRYPOINT ["/bin/api"]
