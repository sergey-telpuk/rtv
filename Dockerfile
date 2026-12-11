FROM golang:1.22-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/rtv ./cmd/rtv

FROM alpine:3.20

RUN apk add --no-cache ca-certificates \
    && adduser -D -u 10001 rtv

WORKDIR /app
COPY --from=builder /out/rtv /app/rtv

RUN mkdir -p /data && chown rtv:rtv /data
USER rtv

ENV TV_TOKEN_FILE=/data/.tv_token

EXPOSE 8080

ENTRYPOINT ["/app/rtv"]
