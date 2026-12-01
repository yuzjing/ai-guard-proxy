# ai-guard-proxy

A lightweight, zero-DB-dependency **LLM In-Flight Concurrency Limiter & SSE Reverse Proxy** written in Go, designed to protect self-hosted inference engines (`vLLM`, `SGLang`, `TGI`) and upstream routers (`New-API`, `One-API`) from VRAM/KV-Cache exhaustion.

## Why `ai-guard-proxy`?

Most LLM gateways and API relays only enforce **RPM / TPM** (requests or tokens per minute). That works for elastic cloud APIs, but fails on **self-hosted GPU/NPU clusters**:

- **KV Cache memory scales with `In-flight Concurrency × Context Length`**, not RPM.
- A single reasoning or long-context RAG request can take 30–60s; even 10 RPM can stack 7+ active requests in VRAM simultaneously.
- Without tenant-level concurrency isolation, one runaway Agent loop triggers a **noisy neighbor** cascade, degrading TTFT for every interactive user.

`ai-guard-proxy` solves this in ~400 lines of idiomatic Go with:

- **Per-Key & Shared-Pool Concurrency Limiting**: Strict semaphores per API Key or shared system pool (`share_pool = true`).
- **Dual-Layer User Isolation**: Optional per-user concurrency limiting inside shared pools via forwarded identity headers (e.g., `X-OpenWebUI-User-Id`).
- **Bounded Queueing with Graceful Timeout**: Smooths traffic bursts by queueing excess requests up to `max_queue` / `queue_timeout_sec` before returning standard OpenAI-compatible `429` JSON errors.
- **Zero-Buffer SSE Streaming & Instant Abort Propagation**: Flushes streaming chunks immediately and cancels upstream inference the instant a client disconnects—reclaiming GPU/NPU compute immediately.
- **Native Prometheus Observability**: Exposes `/metrics` with masked key labels (`sk-abc...xyz`) for zero-leak monitoring.

## Architecture

```text
  WebUI (Shared Key + X-User Header) ─┐
  AI Agents / Dify (Per-App Key)     ─┼─▶ ai-guard-proxy (:8080) ─▶ New-API / vLLM
                                      │     ├─ Layer 1: User Semaphore (Optional)
                                      │     ├─ Layer 2: Key / Pool Semaphore
                                      │     ├─ Bounded Queue + 429 JSON
                                      │     └─ /metrics (Prometheus)
```

## Quick Start

### 1. Run Locally

```bash
cp config.example.toml config.toml
# Edit upstream URL & concurrency rules in config.toml
go mod tidy
go run ./cmd/ai-guard-proxy -config config.toml
```

Or generate a default config via CLI:

```bash
go run ./cmd/ai-guard-proxy -init
```

### 2. Build & Deploy on K3s / Kubernetes

```bash
# Build minimal ~16MB Alpine image
docker build -t ai-guard-proxy:v1.0.0 .

# Import directly into k3s containerd (great for air-gapped / local clusters)
docker save ai-guard-proxy:v1.0.0 | sudo k3s ctr images import -

# Apply ConfigMap, Deployment, and Service
kubectl apply -f deploy/k3s-deploy.yaml
```

## Configuration (`config.toml`)

```toml
[server]
listen = ":8080"
upstream = "http://new-api-svc.new-api.svc.cluster.local:3000"
response_header_timeout_sec = 180
protected_prefixes = ["/v1/"]

[limiter.default]
max_concurrent = 2
max_queue = 4
queue_timeout_sec = 15

[[limiter.rules]]
name = "openwebui-shared"
key_prefix = "sk-webui-"
share_pool = true
max_concurrent = 16
max_queue = 16
queue_timeout_sec = 20
user_header = "X-OpenWebUI-User-Id"
user_max_concurrent = 2
user_max_queue = 2
```

Environment variable overrides:
- `AI_GUARD_CONFIG`: Path to TOML config file (default `config.toml`)
- `AI_GUARD_LISTEN`: Override `server.listen`
- `AI_GUARD_UPSTREAM`: Override `server.upstream`

## Prometheus Metrics

Scrape `/metrics` on port `8080`:

| Metric | Type | Labels | Description |
| :--- | :--- | :--- | :--- |
| `ai_guard_inflight_requests` | Gauge | `bucket` | Active streaming/inference requests |
| `ai_guard_queued_requests` | Gauge | `bucket` | Requests currently waiting in queue |
| `ai_guard_requests_total` | Counter | `bucket`, `status` | Totals (`allowed`, `rejected_queue_full`, `rejected_timeout`, `client_aborted_in_queue`) |
| `ai_guard_queue_wait_seconds` | Histogram | `bucket` | Time spent waiting in queue |

## License

Apache License 2.0
```

---

### 本地拉依赖 & 验证 3 步命令

代码全部贴好后，在项目根目录执行：

```bash
# 1. 拉取依赖生成完整 go.sum 并试跑编译
go mod tidy
go build ./cmd/ai-guard-proxy

# 2. 构建镜像并导入 k3s
docker build -t ai-guard-proxy:v1.0.0 .
docker save ai-guard-proxy:v1.0.0 | sudo k3s ctr images import -

# 3. 部署上线并验证日志
kubectl apply -f deploy/k3s-deploy.yaml
kubectl -n new-api logs -f deploy/ai-guard-proxy
```

