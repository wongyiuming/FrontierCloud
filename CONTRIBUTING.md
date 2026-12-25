# 开发与验证

先阅读 [架构](ARCHITECTURE.md)。本仓库只维护 Plain，使用新的数据卷和独立测试身份。勿导入运行环境数据、证书、私钥、日志、.env、媒体样本或旧仓历史。文档与示例仅用通用占位域名。变更业务行为时同步更新接口、部署说明和回归测试。

All frontend work MUST use HTML, CSS and native JavaScript. Keep native DOM rendering and Web APIs on every public and administrative page. Do not ship JSX, TSX, frontend frameworks or rendering engines.

## 本地检查

建议在独立 Linux 开发机安装 Go 1.26.12、Python 3.12、Node.js 22、Bash、Git、Docker 和 Compose v2。测试临时目录须有多于 1 GiB 可用空间。Linux 权限、挂载、文件锁及证书测试使用 Linux 环境。Redis 测试使用单独的临时实例，严禁指向业务 Redis。

```bash
(
  set -euo pipefail
  bash scripts/test-ci-source.sh
  work=$(mktemp -d "$PWD/.plain-test.XXXXXXXX")
  export TMPDIR="$work"
  cid=$(docker run -d --rm -p 127.0.0.1::6379 redis:7.4.11-alpine)
  trap 'docker stop "$cid" >/dev/null; rm -rf -- "$work"' EXIT
  port=$(docker port "$cid" 6379/tcp | cut -d: -f2)
  export FRONTIERCLOUD_TEST_REDIS_URL="redis://127.0.0.1:$port/14"
  docker compose config --format json >"$work/sqlite.json"
  STORAGE_ENDPOINT=https://storage.example.org SERVER_NAME=storage.example.org docker compose -f docker-compose.storage.yaml config -q
  export FRONTIERCLOUD_TEST_COMPOSE_JSON_DIR="$work"
  CGO_ENABLED=0 go test -p 1 -count=1 -timeout 5m -exec 'sudo --preserve-env=TMPDIR,FRONTIERCLOUD_TEST_REDIS_URL,FRONTIERCLOUD_TEST_COMPOSE_JSON_DIR' ./...
)
```

使用全新、没有 .env 的源码目录。首次运行需要下载依赖。容器构建和私有 CA 验证可参照 `scripts/build-fixture-images.sh` 与 `scripts/test-storage-certificate-containers.sh`。网络故障测试限于隔离浏览器及测试网络。检查 Direct、Relay、主站本地和不同账号读取结果，核对拒绝响应与原始字节，确认播放器没有媒体密钥请求。记录测试环境、跳过项及未覆盖范围。不要提交临时凭据、构建产物或未脱敏的测试日志。
