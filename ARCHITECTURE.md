# FrontierCloud-Gin-Plain 架构

## 业务数据

业务文件、文件名和目录直接保存在应用数据卷。主站和存储节点的工作目录分别由各自的 Compose 项目挂载为 `/app/data`。媒体路径在媒体根目录下解析，管理操作校验路径、归属和文件类型。录音沿用服务分配的对象标识，不能从文件名推断访问权。SQLite 第 16 版记录目录、资源标识、归属、容量、用户和操作状态。初始化使用全新数据卷，启动时拒绝不兼容的布局和数据库。没有媒体密钥、业务密文、路径别名转换或旧数据导入流程。

## 节点和访问

- HTTPS 主站承载管理、目录、播放器及本地存储。内置 Nginx 经专用 Unix socket 转发请求，Web 从受信边界获取访问源。不要向公网暴露内部文件位置、Web 套接字、Redis 或数据目录。
- 存储节点运行 Direct 或 Relay。主站管理已配对成员的容量和路由。读取受各自身份、资源版本和路由策略约束。Direct 浏览器使用限时访问凭据连接存储，Relay 由入口代理。凭据只授权指定操作，本身不能解密文件。节点离线期间遵守已有的传输选择。资源预留和凭据签发依据已协商的操作集合，心跳可达不代表支持所有操作。
- 管理员登录、会话、CSRF、用户身份及私有录音权限在服务端处理。保留 TLS、节点身份和节点间认证。节点私钥和关系凭据由节点保险库保护。管理员下载 TLS 证书私钥使用专用受保护通道。日志和诊断不能记录会话、管理密钥、存储签名、配对包或私钥。
- Web 是每份业务数据唯一的写进程。管理上传绑定所属节点、路径、长度及 SHA-256。完成校验后发布并结算，取消或中断时按预留记录恢复。哈希用于校验完整性。批量下载计划短期保存在当前服务进程内，重启后须重新申请。管理端完整下载在传输中复用已有的内容摘要，部分请求沿用 HTTP Range 语义。下载成功记录表示服务端完成该次发送，HEAD 不计下载。不得对同一数据目录横向复制 Web。
- 主机防火墙组件在 host 网络使用 NET_ADMIN。证书代理独立管理 ACME、续期和发布。管理密钥、节点身份、证书、SQLite 及原文件都属于必要恢复材料。

## 浏览器

All frontend work MUST use HTML, CSS and native JavaScript. Use the DOM, CSS, Canvas, SVG and browser Web APIs. No JSX, TSX, frontend frameworks, framework runtimes or third-party rendering engines are shipped. This applies to public pages, players and administration.

浏览器接收标准媒体响应，按格式使用原生媒体元素或 Media Source Extensions。音频预读受 32 MiB、最多 5 分钟以及服务端缓存指令约束。超过预算时使用滚动读取，不能承诺整首保留、跨页面命中或离线播放。切换曲目时取消过时请求，释放陈旧对象 URL，防止旧的异步结果覆盖当前选择。目录刷新按稳定资源身份复用有效预读，不延长过期时间。已追加媒体段的标题和计数随实际曲目更新。仅在授权允许的范围内预读。录音与管理内容的权限及缓存规则独立于公开播放。

## 运行边界

[部署和备份](README.md) · [SQLite 结构](migrations/README.md) · [协议](protocol/v2/specification.md) · [证书](docs/storage-certificate-control.md) · [日志](docs/log-export.md)

容器以本仓源码构建。源码检查不发布镜像或操作运行环境。验收应使用隔离测试数据，实际核对上传前后字节、原始路径、断点读取、权限拒绝、失效凭据、断网恢复以及重启后节点身份。模拟证书和浏览器结果不能代表真实运营商、公网 CA 或特定车机的行为。

## Certificate lifecycle and local intervention

The Master controller waits for the lifetime of the edge watcher on the shared
published volume before attempting the public serving handshake. No address
is exempted by the certificate controller. A node operator may request renewal through the agent's
private local socket, using the configured identity and automatic issuance
path. Web and the shared status socket cannot request renewal. Success requires
a new managed fingerprint verified at the advertised HTTPS endpoint.

## Public HTTPS and IP policy

The business edge serves HTTPS on TCP 443. Web uses the configured transport
to decide whether route errors can count as strikes. Browser requests for
unknown routes or unsupported methods still return 404 or 405 and appear in
access logs. On HTTPS these errors alone never trigger an IP ban.

The host monitor ignores incoming TCP 443 connection attempts for strike
accounting, even when the listener is down. The Master applies the same rule
to reports from older peers. This changes neither listener discovery nor
enforcement of existing bans, login limits or node authentication.
