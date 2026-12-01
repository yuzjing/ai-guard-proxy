# 第一阶段：强制跑在宿主机原生架构（x86_64），无需 QEMU 模拟
FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src

ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

RUN apk add --no-cache ca-certificates tzdata

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/ai-guard-proxy ./cmd/ai-guard-proxy

# 第二阶段：目标架构镜像（零 RUN 指令，不触发跨架构 exec）
FROM alpine:3.20
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo/Asia/Shanghai /etc/localtime
COPY --from=builder /out/ai-guard-proxy /usr/local/bin/ai-guard-proxy

USER 65534:65534
EXPOSE 8080
ENTRYPOINT ["ai-guard-proxy", "-config", "/etc/ai-guard/config.toml"]