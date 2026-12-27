# 多阶段构建：纯 Go 静态二进制（CGO_ENABLED=0）
FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mshare-server ./cmd/mshare-server

FROM alpine:3.21
RUN adduser -D -H -s /sbin/nologin mshare && mkdir -p /data && chown mshare:mshare /data
COPY --from=builder /out/mshare-server /usr/local/bin/mshare-server
COPY deploy/config.example.yaml /etc/multi-share/config.yaml
USER mshare
VOLUME ["/data"]
EXPOSE 8080/tcp 3478/udp
ENTRYPOINT ["/usr/local/bin/mshare-server"]
CMD ["-config", "/etc/multi-share/config.yaml"]
