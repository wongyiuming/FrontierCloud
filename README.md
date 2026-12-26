# FrontierCloud-Gin-Plain

独立的 Go 媒体服务。媒体、歌词、封面、录音及其业务目录以明文保存，播放器用 HTTPS 读取普通媒体字节，支持 Range、预加载与中断恢复。没有媒体密钥下发、浏览器媒体解密或解密 Service Worker。保留管理员登录、用户会话、资源权限检查、节点认证和 HTTPS。

**仅限全新部署。** 使用独立主机或全新目录、数据库和 Docker 卷。不可挂入其他版本的数据、密钥或数据库，不提供旧密文的读取、转换、降级或原地升级。主站和存储都应使用同一份 Plain 源码。能读取磁盘或备份的人也能读取业务文件，请限制宿主机、快照与备份的访问权限。不要把数据目录直接配置成静态站点。

## 实验分支的语音控制

在 HTTPS 音乐播放器里，停车后点一次 **开启驾驶语音** 并允许麦克风。看到“正在听”后直接说普通话，每条指令之间稍作停顿，也可以在口令前加“小云”。切歌不需要再次点击。说 **关闭语音** 可立即停止并清除开启偏好。回到主页会结束本页监听，重新进入音乐播放器时，只有此前主动开启且麦克风权限仍有效才会尝试自动恢复。

| 操作 | 可以这样说 |
| --- | --- |
| 切歌与点播 | 上一首、下一首、跳过这首歌、播放第三首、播放《完整曲名》 |
| 播放和进度 | 暂停、继续放、从头播放、快退十秒、快进三十秒、跳到一分二十秒 |
| 音量 | 大声一点、音量调到百分之四十、静音、取消静音 |
| 歌词和列表 | 显示歌词、退出歌词、打开歌单、收起歌单（队列收放仅限宽屏音乐播放器） |
| 导航 | 返回分类、回退到主页、打开音乐、打开视频 |

音频和视频播放器都可点 **语音** 或按 `V` 打开面板，单次说话、输入指令或点示例。视频也支持“上一集”“下一个视频”。点播仅匹配当前列表中的唯一完整标题，同名请用序号。

识别使用浏览器的 Web Speech API，浏览器可能联网处理声音。本站不录制或保存语音指令。没有语音识别服务的浏览器可使用文字指令。车机切到导航、锁屏或冻结网页时，系统可能中断监听，返回播放器后会尝试恢复。背景人声和扬声器也可能触发口令，请停车后设置和测试。

## 在线首装

在专用 Linux 主机上使用 Bash、Git、Docker Engine 和 Docker Compose v2，建议使用 Compose 2.40.3 或更新版。先确保 Git 有此私有仓库的读取权限，能访问 Go 模块源、基础镜像和系统软件源。首次构建要编译并测试 Go 代码，预留足够内存、磁盘和时间。**无需填写版本号**，下方命令检出当前 main 并将提交号记在本地 .env 中。应用与 Nginx 从源码构建，基础镜像、Redis 和 coturn 仍需拉取。后续重启不会自动跟踪远端。

| 角色 | 开放端口 | 数据目录 |
| --- | --- | --- |
| site 主站 | TCP 80、443、3478 和 UDP 3478 | `./plain-data` |
| direct 存储 | TCP 80、443 和 UDP 3478 | `./plain-storage-data` |
| relay 存储 | TCP 80、来自主站的 TCP 8443 和 UDP 3478 | `./plain-storage-data` |

公网域名的解析需指向本机，也可使用公网 IPv4。HTTP-01 首次签发和续期均需保留 TCP 80，本机须能通过 HTTPS 回访自身。以下命令使用 IPv4 绑定，双栈部署见[证书与网络](docs/storage-certificate-control.md)。主机防火墙服务使用 host 网络和 NET_ADMIN 权限，读取 Docker NAT 规则并实施 IP 封禁。使用前确认主机允许此操作。确保没有同名容器项目、数据卷或外部环境变量覆盖 Compose 配置。

在**每台新主机**上粘贴一次整段命令，按提示选择角色并输入主机名。使用干净的工作目录。

```bash
(
  set -euo pipefail
  umask 077
  read -rp 'Role (site, direct, relay) [site] > ' role </dev/tty
  role=$(printf '%s' "$role" | tr 'A-Z' 'a-z')
  if [[ -z "$role" ]]; then role=site; fi
  case "$role" in site|direct|relay) ;; *) echo 'Invalid role' >&2; exit 1 ;; esac
  read -rp 'Public DNS name or IPv4 address > ' host </dev/tty
  [[ "$host" =~ ^[a-zA-Z0-9][a-zA-Z0-9.-]*$ ]] || { echo 'Invalid host' >&2; exit 1; }
  dir="frontiercloud-plain-$role"
  [[ ! -e "$dir" ]] || { echo "Directory exists: $dir" >&2; exit 1; }
  git clone --single-branch --branch main https://github.com/wongyiuming/FrontierCloud-Gin-Plain.git "$dir"
  cd "$dir"
  {
    printf 'FRONTIERCLOUD_REVISION=%s\nTLS_ENABLED=true\nSERVER_NAME=%s\n' "$(git rev-parse HEAD)" "$host"
    if [[ "$role" != site ]]; then
      printf 'COMPOSE_FILE=docker-compose.storage.yaml\nSTORAGE_TRANSPORT=%s\n' "$role"
      if [[ "$role" == direct ]]; then
        printf 'STORAGE_ENDPOINT=https://%s\n' "$host"
      else
        printf 'STORAGE_ENDPOINT=https://%s:8443\nSTORAGE_PORT=8443\n' "$host"
      fi
    fi
  } >.env
  docker compose config -q
  docker compose build
  docker compose up -d --no-build
  docker compose ps -a
)
```

## 首次访问和配对

进入对应的项目目录。初始化容器完成后应退出并返回 0。证书就绪前可能需要等待。以下命令仅在私密终端运行，管理密钥与配对包不得发到聊天、工单或日志系统。

```bash
cd frontiercloud-plain-site
docker compose exec -T web /app/frontiercloud certificate-ready
docker compose exec -T web cat /run/frontiercloud-secrets/admin_key
```

打开 `https://你的主机名/`，管理员登录路径为 `/api/v1/media/admin/login`。新主站本地初始配额 1 GiB，写入另需保留 1 GiB 物理可用空间。上传时选择可写节点，在管理界面维护目录。用非管理员浏览器验证播放、拖动和切歌。

在未配对的存储主机上执行以下命令，Relay 使用 `cd frontiercloud-plain-relay`。存储节点不提供管理站点。

```bash
cd frontiercloud-plain-direct
docker compose exec -T web /app/frontiercloud certificate-ready
docker compose exec -T web /app/frontiercloud storage-status
docker compose exec -T web /app/frontiercloud storage-pair
```

把一次性配对包交给主站管理员完成配对，启用存储并分配容量。分别上传到本地、Direct 或 Relay 后，从用户页面播放并检查 Range 请求。Direct 的客户端需能访问存储域名，Relay 经主站转发，网络故障时不切换已选传输。

## 离线构建

同架构、联网、已安装 Docker 和 Python 3.12 的准备机在仓库根目录执行以下命令。目标目录必须尚不存在。

```bash
python3 -m scripts.offline_build prepare "$HOME/plain-kit"
```

将整个 `plain-kit` 通过可信方式传到离线 Docker 主机。以下命令从包内固定的源码和依赖编译主站。若构建存储，在 build 命令后追加 `--storage`。

```bash
cd "$HOME/plain-kit"
python3 -m scripts.offline_build build "$HOME/plain-install"
cd "$HOME/plain-install"
```

主站复制 `.env.example` 为 `.env` 并填写 SERVER_NAME。存储复制 `.env.storage.example` 并填写 SERVER_NAME、STORAGE_ENDPOINT 和传输参数，另在 .env 加入 `COMPOSE_FILE=docker-compose.storage.yaml`。然后执行 `docker compose up -d --pull never --no-build`。此方式解决离线编译依赖，公网证书签发、续期和节点互访仍需网络。完全断网时仅可在隔离环境中以主站配置 `TLS_ENABLED=false`、`SERVER_NAME=localhost` 运行受限 Standalone，不能据此验证 HTTPS 管理与配对。

## 运维

- 使用 `docker compose ps -a` 和 `docker compose logs --tail 80 certificate-agent host-port-monitor web` 排查问题。配对包只通过私密终端按需获取，服务启动时不会向日志写入配对包。证书错误先核对 DNS、回访、防火墙和主机时间。上传空间不足时核对配额、文件系统剩余空间和未完成预留。
- 同版本重建使用 `docker compose up -d --no-build --force-recreate`，保留项目名、配置、数据目录、密钥与证书卷。不要使用 `down -v`。每份数据只能由一个 Web 进程写入。
- 更新前停止写入，停机备份 .env、整个数据目录、所有命名卷、对应提交和镜像。恢复时先停止服务，在相同项目名下恢复同一时间点的完整快照与对应版本，核对身份、目录、原文件和权限后再开放流量。不要直接用旧二进制打开另一版本数据库。
- 参阅[架构](ARCHITECTURE.md)、[开发验证](CONTRIBUTING.md)、[日志导出](docs/log-export.md)、[存储退出](docs/node-safe-retirement.md)和[节点协议](protocol/v2/specification.md)。
