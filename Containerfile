# 第一阶段：强制跑在宿主机原生架构（x86_64），无需 QEMU 模拟
FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src

ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

COPY go.mod go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -ldflags="-s -w" -o /out/ai-guard-proxy ./cmd/ai-guard-proxy

# 第二阶段：Debian 13 Distroless 静态镜像（带 nonroot 用户、CA 证书与完整时区数据）
FROM gcr.io/distroless/static-debian13:nonroot
ENV TZ=Asia/Shanghai

COPY --from=builder /out/ai-guard-proxy /usr/local/bin/ai-guard-proxy

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/ai-guard-proxy", "-config", "/etc/ai-guard/config.toml"]