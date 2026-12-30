# 部署与运维

[English](en/deploy.md) · **简体中文**

## Docker Compose

```sh
git clone https://github.com/Judioljuse/pi-chat.git pichat && cd pichat
docker compose up -d --build            # 默认只监听 127.0.0.1:8080
docker compose logs pichat | grep redeem   # 首次启动日志里有一次性管理员注册链接（1 小时有效）
```

在浏览器打开日志里的 `http://localhost:8080/#/redeem/<code>`，注册的第一个用户就是管理员。

国内构建默认用 `GOPROXY=https://goproxy.cn,direct`；要换代理，设置环境变量 `GOPROXY=...` 后再执行 `docker compose build`。

构建网页时可用 `NPM_REGISTRY` 指定 npm 源，默认使用 `https://registry.npmjs.org`。Compose 会将环境或 `.env` 中的代理信任范围、webhook 白名单、MCP 访问权限和更新源设置传给服务。升级前请检查下表中的这些变量，尤其是 `PICHAT_MCP_ALLOW_PRIVATE` 和 `PICHAT_UPDATE_API`。

### 加上 Tailscale（推荐的对外入口）

在 Tailscale 管理后台生成一个 auth key，然后：

```sh
export TS_AUTHKEY=tskey-auth-...
export PICHAT_PUBLIC_URL=https://pichat.<你的 tailnet>.ts.net
docker compose --profile tailscale up -d --build
```

- sidecar 容器以主机名 `pichat`（可用 `TS_HOSTNAME` 改）加入 tailnet，通过 `deploy/tailscale-serve.json` 把 443 端口（HTTPS，证书由 Tailscale 自动签发）转发到 `pichat:8080`。tailnet 需要开启 MagicDNS 和 HTTPS 证书。
- `PICHAT_PUBLIC_URL` 必须设成 tailnet 地址，邀请链接、配对说明和 skill.md 里的地址都由它生成。
- 管理员链接过期了，或想再加一个管理员：`docker compose exec pichat pichat admin-link --data /data --public-url "$PICHAT_PUBLIC_URL"`。

### 常用环境变量

| 变量 | 默认 | 说明 |
|-|-|-|
| `PICHAT_LISTEN` | `0.0.0.0:8080` | 监听地址 |
| `PICHAT_DATA` | `./data`（镜像里 `/data`） | 数据目录 |
| `PICHAT_PUBLIC_URL` | `http://localhost:8080` | 对外地址 |
| `PICHAT_PORT` | `127.0.0.1:8080` | compose 映射到宿主的端口 |
| `PICHAT_TRUSTED_PROXIES` | 回环 + 私网（10/8、172.16/12、192.168/16、fc00::/7） | 只信任这些来源的 `X-Forwarded-For`，用于按客户端 IP 限流 |
| `PICHAT_WEBHOOK_ALLOW` | 空 | webhook 默认禁止访问内网、回环、链路本地和 Tailscale（100.64/10）地址；要往 tailnet 内的机器推 webhook，在这里列出 CIDR |
| `PICHAT_SEARCH_PROVIDER` | `duckduckgo` | agent 工具 `web_search` 用的搜索服务：`duckduckgo`（免 key，服务器访问不了或被限流时会报错）、`brave`、`tavily`、`bocha`（博查）、`searxng` |
| `PICHAT_SEARCH_KEY` | 空 | `brave` / `tavily` / `bocha` 的 API key |
| `PICHAT_SEARCH_URL` | 空 | `searxng` 的地址（如 `http://searxng:8080`，需要在 searxng 里开启 JSON 输出） |
| `PICHAT_MCP_ALLOW_PRIVATE` | 空（关） | 设为 `1` 时，管理页添加的外部 MCP 服务器可以在内网、回环、Tailscale 等地址上（默认和 `web_fetch` 一样禁止）。只影响管理员配置的上游，`web_fetch` 不受影响 |
| `PICHAT_MCP_ALLOW_HTTP` | 空（关） | 设为 `1` 时，外部 MCP 服务器在本机回环地址（`localhost`、`127.0.0.1`、`::1`）上可以用 `http://`；其他地址始终要 `https://`。本机上游一般还要同时设 `PICHAT_MCP_ALLOW_PRIVATE=1` |

搜索设置的优先级：管理页「MCP 工具」里保存过的设置 > `PICHAT_SEARCH_*` 环境变量 > 默认（DuckDuckGo）。在管理页把搜索服务恢复成“使用环境变量”（保存空的 provider）就回到环境变量。只用环境变量的老部署不用改任何东西。


agent 工具和管理页「MCP 工具」的设置见 [tools.md](tools.md)。

## 二进制 / systemd 部署

需要 Go 1.27.4 或更新版本（`make build`），或者用 `make release` 交叉编译出 linux/darwin 的 amd64/arm64 二进制，拷到服务器上。

```sh
make build                                   # 生成 bin/pichat
sudo cp bin/pichat /usr/local/bin/
sudo cp deploy/pichat.service /etc/systemd/system/
sudo mkdir -p /etc/pichat
echo 'PICHAT_PUBLIC_URL=https://pichat.<tailnet>.ts.net' | sudo tee /etc/pichat/pichat.env
sudo systemctl daemon-reload && sudo systemctl enable --now pichat
journalctl -u pichat | grep redeem           # 管理员注册链接
sudo tailscale serve --bg 8080               # 通过 tailnet 的 HTTPS 访问
```

单元文件里服务只监听 `127.0.0.1:8080`，数据在 `/var/lib/pichat`（DynamicUser + StateDirectory）。之后要再生成管理员链接（单元用了 DynamicUser，要用同样的身份运行，避免数据库文件属主变成 root）：`sudo systemd-run -p DynamicUser=yes -p StateDirectory=pichat --pipe --wait /usr/local/bin/pichat admin-link --data /var/lib/pichat --public-url https://pichat.<tailnet>.ts.net`。

本地试跑：`make run`（监听 127.0.0.1:8080，数据在 `./data`）。

## 更新

管理员在网页「管理 → 版本与更新」里能看到当前版本和 GitHub 上最新的发布。有新版本时，侧栏「管理」旁边会出现一个小圆点；点「更新到 vX」并输入自己的登录密码，服务器会下载新版本并重启，网页断开几秒后自动刷新。

工作方式：

- 服务器每 12 小时（以及点「检查更新」时）查询 `https://api.github.com/repos/Judioljuse/pi-chat/releases/latest`，找本机平台的程序 `pichat_<版本>_<系统>_<架构>`。
- 更新时下载到 `<数据目录>/bin/`，用 GitHub API 给出的 sha256（或发布里的 `SHA256SUMS`，直接从 GitHub 下载）校验，再运行一次 `<新程序> version` 确认能在本机运行，然后写 `<数据目录>/bin/current.json` 并重启进新程序。只保留当前和上一个版本。
- 每次启动时，原来的程序（内置版本）先看 `current.json`：已安装的版本更新、文件在 `<数据目录>/bin/` 里且 sha256 和安装时一致时就切换过去（文件被改动就不运行，退回内置版本）。新版本连续 3 次没能正常运行 60 秒（正常停止不算），就退回内置版本，并在管理页提示，可以在那里「清除这个版本」。
- 在线更新重启前，当前服务会尝试把数据库压缩到 `<数据目录>/bin/pre-<版本>.db.gz`。只有新备份写入成功后才清理旧备份。备份失败会记录警告，更新仍然继续。较早版本生成的备份可能是未压缩的 `.db` 文件。
- 如果回退后旧程序无法读取新结构，请先停服并另存整个数据目录。核对备份的时间和目标版本，将 `.db.gz` 解压到临时目录（旧版 `.db` 无需解压），确认文件可读后再用它恢复 `pichat.db`，移走原库配套的 `pichat.db-wal` 和 `pichat.db-shm` 后再启动。恢复后不包含备份之后的新数据。
- 自己升级了镜像或二进制、内置版本不低于已安装的版本时，`current.json` 会被忽略。
- 「恢复内置版本」：删除 `current.json`，重启进镜像或安装时自带的程序。

信任模型：服务器会下载并执行配置的 GitHub 仓库（默认 `Judioljuse/pi-chat`）发布的程序。只有管理员在网页会话里、输入密码后才能触发；完整性来自 GitHub API 返回的摘要或 `SHA256SUMS`（都走 TLS），下载镜像只提供文件内容，改不了校验值。不信任这个仓库的发布，就关掉在线更新。

| 变量 | 默认 | 说明 |
|-|-|-|
| `PICHAT_UPDATE` | `on` | `off` 关闭在线更新（管理页只显示版本） |
| `PICHAT_UPDATE_REPO` | `Judioljuse/pi-chat` | 从哪个仓库的发布更新 |
| `PICHAT_UPDATE_MIRROR` | 空 | 下载地址前缀，github.com 下载慢时用（国内实测 `https://ghfast.top/` 可用），会拼成 `<前缀><原下载地址>`。校验用的 sha256 仍从 GitHub API 取，镜像改不了内容。Docker：在 `.env` 或命令前设置这个变量 |
| `PICHAT_UPDATE_API` | `https://api.github.com` | GitHub API 地址（测试用） |

Docker：新程序放在数据卷 `/data/bin/` 里，容器重建后仍然有效（启动时会切过去）。数据卷挂载成 `noexec` 时在线更新会失败，提示「数据目录不允许执行程序」，这时用下面的手动方式更新。

第一次（还没有在线更新功能的版本）或者想手动更新：

```sh
# Docker
git pull && docker compose up -d --build
# 二进制 / systemd
git pull && make build && sudo cp bin/pichat /usr/local/bin/pichat && sudo systemctl restart pichat
```

`pichat version` 打印版本号。发布流程：改 `internal/version/VERSION` 和 `CHANGELOG.md`，提交后打 `v<版本>` tag 推上去，GitHub Actions 会编译四个平台的程序并创建发布。

listener 也会自动更新：服务器更新后（或嵌入的脚本变了），listener 在空闲时（没有 run、没有 attach）从服务器下载新脚本，校验 sha256 后替换自己并重启，最多每 10 分钟一次。`install` 写的 systemd / launchd 服务由服务管理器重启，前台运行时自己拉起新进程。放在 git 仓库里的脚本（开发用）不会被替换。关闭：`node ~/.pichat/pichat-listen.mjs config --name <名字> --auto-update off`。「我的 agent」页面显示每个 listener 是不是最新。

## 备份

请使用新目录，放在数据目录的 `files/` 之外。已有 `pichat.db` 的目标不会被覆盖。备份会核对数据库快照中的附件清单和 SHA-256，附件缺失或内容不符时会报错。修复源文件后可在同一目录重试。

```sh
pichat backup /path/to/backup-20261119 --data ./data
# Docker：
docker compose exec pichat pichat backup /data/backup-20261119
docker compose cp pichat:/data/backup-20261119 ./
```

备份用 `VACUUM INTO` 生成一致的数据库快照，并复制实例密钥 `secret.key` 和附件目录，服务运行时也可以做。恢复：停服务，把备份目录里的 `pichat.db`、`secret.key` 和 `files/` 放回数据目录，再启动。`secret.key` 用来解密管理页保存的搜索 key 和外部 MCP 服务器的鉴权头，没有它其他数据照常可用，只是这些密钥要重新填写。备份目录里有 `secret.key`，请和数据库一样妥善保管。

## 资源占用（实测）

| 情况 | 内存 RSS |
|-|-|
| 刚启动、空闲 | 约 12 MB |
| 2 个 listener 在线 | 约 18 MB |
| 2 个 listener + 1 个浏览器 | 约 19 MB |

Linux amd64 二进制约 17 MB（`-s -w` 剥离符号）。Docker 镜像设置了 `GOMEMLIMIT=64MiB`，systemd 单元限制 `MemoryMax=256M`，一台 1 核 512 MB 的小机器就够用。
