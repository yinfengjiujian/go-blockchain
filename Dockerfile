# syntax=docker/dockerfile:1

FROM golang:1.24-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/duanBlock .

FROM alpine:3.21

RUN apk add --no-cache ca-certificates wget \
    && addgroup -S duanblock \
    && adduser -S -G duanblock duanblock \
    && mkdir -p /data /shared \
    && chown -R duanblock:duanblock /data /shared

COPY --from=builder /out/duanBlock /usr/local/bin/duanBlock

USER duanblock
WORKDIR /home/duanblock

EXPOSE 3000 9991

ENTRYPOINT ["/usr/local/bin/duanBlock"]
CMD ["--mode", "demo", "--datadir", "/data", "--block-time", "5s"]
