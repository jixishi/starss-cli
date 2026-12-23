# starss-cli

Starss API 的命令行工具：用标准 OpenAI 接口完成 **文生图**、**图编辑**、**H3 视频生成** 和 **auto-hd 视频超分**，也支持测试 Cloudflare 优选 IP 并写入 hosts。

- GitHub：[https://github.com/jixishi/starss-cli](https://github.com/jixishi/starss-cli)
- 文档：[https://api.starss.cc/docs#cli](https://api.starss.cc/docs#cli)
- Starss API 控制台：[https://api.starss.cc/](https://api.starss.cc/)

## 功能

- **文生图**：调用 `POST /v1/images/generations`，兼容标准 OpenAI 图像请求格式。
- **图编辑**：调用 `POST /v1/images/edits`（multipart/form-data），支持多张参考图和蒙版。
- **H3 视频生成**：调用 `POST /v1/videos`，支持 `MiniMax-H3`（768P/2K/1440P）和 `minimax-h3-1440p`（自动 1440P 两阶段），支持首尾帧图片 URL。
- **视频超分**：`upscale` 子命令调用 `auto-hd`，把已有 HTTPS 视频独立超分为 1440P。
- **异步轮询与下载**：视频任务自动轮询状态并在完成后下载 MP4；支持 `--no-wait` 只提交、`--task-id` 断点续查。
- **本地 PNG 输出**：自动解码 `b64_json` 并保存为 PNG；JPEG/GIF 会自动转换成真正的 PNG。
- **尺寸换算**：支持 `1K/2K/4K` 与 15 种画面比例，自动换算成标准 `WxH` 像素值。
- **Cloudflare 优选 IP**：`cf` 子命令自动测速并安全写入系统 hosts。
- **内嵌 Agent Skill**：`starss-cli -skill` 可直接输出 Agent 使用指南。

## 安装

### 下载预编译版本

前往 [GitHub Releases](https://github.com/jixishi/starss-cli/releases/latest) 下载对应系统的可执行文件，解压后放入 `PATH` 即可使用。

### 使用 Go 安装

需要 Go 1.23 或更高版本：

```bash
go install github.com/jixishi/starss-cli@latest
```

### 从源码构建

```bash
git clone https://github.com/jixishi/starss-cli.git
cd starss-cli
go build -trimpath -ldflags "-s -w" -o starss-cli .
```

Windows 下把输出文件名写成 `starss-cli.exe`：

```powershell
go build -trimpath -ldflags "-s -w" -o starss-cli.exe .
```

> 下文的命令以 `starss-cli` 为例，Windows 用户请使用 `starss-cli.exe`（PowerShell 中可写 `.\starss-cli.exe`）。

## 配置

在 Starss API 控制台创建令牌后，通过环境变量提供 API Key：

```powershell
# Windows PowerShell
$env:STARSS_API_KEY = "sk-xxx"
```

```bash
# Linux / macOS
export STARSS_API_KEY=sk-xxx
```

| 环境变量 | 必填 | 说明 |
| --- | --- | --- |
| `STARSS_API_KEY` | 是 | Starss API 令牌；也兼容 `NEWAPI_API_KEY`，或使用 `--api-key` 传入 |
| `STARSS_IMAGE_MODEL` | 否 | 覆盖默认模型 `openai-upscale/gpt-image-2.6` |
| `STARSS_BASE_URL` | 否 | 覆盖 API 根地址，默认 `https://api.starss.cc/v1`；不带 `/v1` 时自动补全 |

## 快速开始

### 文生图

```bash
# 基础用法
starss-cli image "一只穿粉色牛仔裙的白色小猫" -o cat.png

# 2K 横屏
starss-cli image "赛博朋克城市夜景" --resolution 2K --ratio 16:9 -o city.png

# 一次生成 2 张 4K 竖屏海报
starss-cli image "极简香水海报" --resolution 4K --ratio 9:16 -n 2 -o posters/poster.png
```

### 图编辑

```bash
# 单图编辑
starss-cli edit "把背景换成雪山日落" --image photo.png --resolution 2K --ratio 16:9 -o snowy.png

# 多参考图 + 蒙版
starss-cli edit "把红色圆形改成蓝色" --image a.png --image b.png --mask mask.png -o out.png
```

### H3 视频生成

```bash
# 768P 文生视频（默认模型 MiniMax-H3，默认时长 5 秒）
starss-cli video "一只红色小球缓慢滚过白色桌面，镜头固定" --resolution 768P --duration 5 -o ball.mp4

# 自动 1440P 生成 + 超分两阶段
starss-cli video "海边日落延时摄影，镜头缓慢推进" --model minimax-h3-1440p --duration 5 -o sunset.mp4

# 2K/1440P + 首帧图片
starss-cli video "镜头缓缓推进，人物微笑" --resolution 1440P --duration 3 --image https://cdn.example/first.png -o shot.mp4

# 只提交任务，稍后用 --task-id 查询并下载
starss-cli video "城市夜景延时" --no-wait -o city.mp4
starss-cli video --task-id <任务ID> -o city.mp4
```

### 已有视频超分（auto-hd）

```bash
# 将公开可访问的 HTTPS 视频超分为 1440P（resolution 参数固定为 2k）
starss-cli upscale https://example.com/source.mp4 --duration 3 -o hd.mp4
```

### Cloudflare 优选 IP

```bash
# 只测速并打印结果，不写入 hosts
starss-cli cf --dry-run

# 测速并把优选 IP 写入系统 hosts
starss-cli cf

# 自定义参数
starss-cli cf --host api.starss.cc --samples 1024 --concurrency 48 --timeout 3s
```

### 帮助与内嵌指南

```bash
starss-cli --help
starss-cli image --help
starss-cli edit --help
starss-cli video --help
starss-cli upscale --help
starss-cli cf --help
starss-cli -skill
```

## 命令参考

### 通用说明

- 提示词可以写成第一个位置参数，也可以用 `-p` / `--prompt` 传入；包含空格、引号或中文标点时请用引号包裹。
- 至少需要设置 `STARSS_API_KEY`（或 `NEWAPI_API_KEY`），也可以用 `--api-key` 临时传入。
- 长耗时生图/图编辑由服务端自动发送保活心跳，CLI 会持续等待并正确解析最终 JSON；请求超时默认 15 分钟，可用 `--timeout` 调整。

### image — 文生图

```bash
starss-cli image "<提示词>" [选项]
```

### edit — 图编辑

```bash
starss-cli edit "<编辑要求>" --image <输入图> [选项]
```

### 通用选项

| 选项 | 说明 |
| --- | --- |
| `-o, --output <路径或目录>` | 输出 PNG 路径或目录；不传时在当前目录生成 `image-YYYYMMDD-HHMMSS.png` |
| `-m, --model <模型>` | 图像模型，默认 `openai-upscale/gpt-image-2.6` |
| `-n <数量>` | 生成数量，1–10，默认 1 |
| `--resolution <1K\|2K\|4K>` | 分辨率档位；与 `--ratio` 配合换算成像素尺寸 |
| `--ratio <比例>` | 画面比例，支持 15 种（见下方表格） |
| `--size <WxH\|auto>` | 直接传给 API 的 `size` 字段；与 `--resolution`/`--ratio` 互斥 |
| `-q, --quality <档位>` | 可选画质，原样传给 API，例如 `low`、`medium`、`high`、`auto` |
| `--api-key <key>` | 覆盖环境变量中的 API Key |
| `--base-url <url>` | 覆盖 API 根地址（默认已含 `/v1`） |
| `--timeout <时长>` | 请求与生成等待超时，默认 `15m`；长耗时生图由服务端自动保活 |

### edit 专属选项

| 选项 | 说明 |
| --- | --- |
| `-i, --image <文件>` | 输入图片路径，可重复传入多张参考图 |
| `--mask <文件>` | 蒙版 PNG，透明区域表示要编辑的位置 |

### video — H3 视频生成

```bash
starss-cli video "<提示词>" [选项]
```

| 选项 | 说明 |
| --- | --- |
| `-m, --model <模型>` | `MiniMax-H3`（默认）或 `minimax-h3-1440p` |
| `--duration <秒>` | 视频时长，1–15 的整数秒，默认 5 |
| `--resolution <档位>` | `768P`、`2K`、`1440P`；不指定时 `MiniMax-H3` 默认 768P，`minimax-h3-1440p` 固定 1440P |
| `--ratio <比例>` | 画面比例，如 `16:9`、`9:16`、`adaptive`；纯文本未指定时默认 `16:9` |
| `--image <URL>` | 首帧图片 URL（图生视频） |
| `--last-image <URL>` | 尾帧图片 URL（图生视频） |
| `-o, --output <out.mp4>` | 输出 MP4 路径或目录；默认 `video-YYYYMMDD-HHMMSS.mp4` |
| `--no-wait` | 只提交任务，不等待完成和下载 |
| `--task-id <任务ID>` | 查询已有任务，等待完成并下载（跳过提交） |
| `--poll-interval <时长>` | 轮询间隔，默认 `5s` |
| `--timeout <时长>` | 等待超时，默认 `30m` |
| `--api-key <key>` | 覆盖环境变量中的 API Key |
| `--base-url <url>` | 覆盖 API 根地址（默认已含 `/v1`） |

视频任务流程：`POST /v1/videos` 创建任务 → `GET /v1/videos/{id}` 轮询状态 → 完成后 `GET /v1/videos/{id}/content` 下载并保存为 MP4。`minimax-h3-1440p` 和 `1440P`/2K 自动流程为生成+超分两阶段，按秒计费。

### upscale — 视频超分（auto-hd）

```bash
starss-cli upscale <视频URL> [选项]
```

| 选项 | 说明 |
| --- | --- |
| `--video-url <URL>` | 源视频 HTTPS URL；也可直接作为第一个位置参数 |
| `--duration <秒>` | 源视频时长（可选，可含小数，最长 86400）；建议接近源视频实际时长 |
| `--resolution <档位>` | 当前仅支持 `2k`（成品目标 1440P） |
| `-o, --output <out.mp4>` | 输出 MP4 路径或目录；默认 `video-YYYYMMDD-HHMMSS.mp4` |
| `--no-wait` / `--task-id` / `--poll-interval` / `--timeout` | 同 `video` 命令 |

源视频必须是可公开读取的 HTTPS 地址（不能是本机文件路径或需要登录的页面地址）；支持常见视频扩展名（建议 `.mp4`）。

### cf — Cloudflare 优选 IP

| 选项 | 默认值 | 说明 |
| --- | --- | --- |
| `--host <域名>` | `api.starss.cc` | 要写入 hosts 的域名 |
| `--hosts <文件>` | 系统 hosts | 指定 hosts 文件路径 |
| `--samples N` | `512` | 从 Cloudflare 官方 IPv4 段采样的 IP 数量（1–4096） |
| `--concurrency N` | `32` | 并发测速数（1–256） |
| `--timeout <时长>` | `3s` | 单个 IP 测速超时 |
| `--port N` | `443` | HTTPS 端口 |
| `--path <路径>` | `/api/status` | 用于验证的 HTTPS 路径 |
| `--top N` | `5` | 复测并显示前 N 个候选（1–20） |
| `--dry-run` | 关闭 | 只测速并打印结果，不写入 hosts |
| `--candidates <文件>` | — | 自定义候选 IP 文件（每行一个 IPv4） |
| `--ranges-file <文件>` | — | 自定义 Cloudflare IPv4 CIDR 文件 |

## 分辨率与比例

`--resolution` 与 `--ratio` 组合时，CLI 会换算成标准 OpenAI `size` 字段的 `宽x高` 像素值：

| 比例 | 1K | 2K | 4K |
| --- | --- | --- | --- |
| 1:1 | 1024x1024 | 2048x2048 | 2880x2880 |
| 3:2 | 1536x1024 | 2048x1360 | 3520x2336 |
| 2:3 | 1024x1536 | 1360x2048 | 2336x3520 |
| 4:3 | 1024x768 | 2048x1536 | 3312x2480 |
| 3:4 | 768x1024 | 1536x2048 | 2480x3312 |
| 5:4 | 1280x1024 | 2560x2048 | 3216x2576 |
| 4:5 | 1024x1280 | 2048x2560 | 2576x3216 |
| 16:9 | 1536x864 | 2048x1152 | 3840x2160 |
| 9:16 | 864x1536 | 1152x2048 | 2160x3840 |
| 2:1 | 2048x1024 | 2688x1344 | 3840x1920 |
| 1:2 | 1024x2048 | 1344x2688 | 1920x3840 |
| 21:9 | 2016x864 | 2688x1152 | 3840x1648 |
| 9:21 | 864x2016 | 1152x2688 | 1648x3840 |
| 3:1 | 1536x512 | 3072x1024 | 3840x1280 |
| 1:3 | 512x1536 | 1024x3072 | 1280x3840 |

换算规则：

- 同时给出 `--resolution` 和 `--ratio`：按上表换算成 `WxH` 传入 `size`。
- 只给 `--ratio`：分辨率默认 `1K`。
- 文生图只给 `--resolution`：比例默认 `1:1`。
- 图编辑只给 `--resolution`：尽量沿用第一张输入图的画面比例（取最接近的支持比例）。
- 两者都不给：不发送 `size`，由模型决定（文生图通常为 1K/1:1，图编辑通常沿用输入图尺寸）。
- 直接给 `--size`：原样传给 API，可写 `2048x1152`、`auto` 等；不要与 `--resolution`/`--ratio` 同时使用。

## 输出说明

- 成功时每张图打印一行：`✅ 已保存: <绝对路径> (<宽>x<高>, PNG)`；有优化提示词时额外打印 `📝 优化提示词: ...`。
- 默认输出 `image-YYYYMMDD-HHMMSS.png`；`-n` 多张时自动追加 `-1`、`-2` 等序号。
- `-o out.png` 且只生成 1 张时写入 `out.png`；生成多张时写入 `out-1.png`、`out-2.png`……
- `-o` 指向已存在的目录或以 `/`、`\` 结尾时，按默认文件名写入该目录；父目录不存在会自动创建。
- 输出必须是 `.png` 扩展名（省略扩展名时自动补 `.png`）；返回数据若实际是 JPEG/GIF，会自动转换为真正的 PNG。
- 失败时退出码为 1，错误输出到 stderr；所有图片会先全部解码校验，再统一写入，不会生成半成品 PNG。

## Cloudflare 优选 IP 说明

`starss-cli cf` 的流程：

1. 默认从 Cloudflare 官方 IPv4 段（`https://www.cloudflare.com/ips-v4`，获取失败时使用内嵌 [cf_ranges.txt](cf_ranges.txt) 快照）均匀采样候选 IP。
2. 对每个候选直连 443 端口，使用目标域名做 TLS SNI/证书校验，并请求 `https://<host>/api/status`；HTTP 200–399 视为可用。
3. 对前 `--top` 个候选各复测 3 次取中位数，最低者作为优选 IP。
4. 写入 hosts 的幂等标记块：

```text
# >>> starss-cli cf-best >>>
<优选IP> <host>
# <<< starss-cli cf-best <<<
```

- 写入前会把原 hosts 备份为 `<hosts>.starss-cli.bak`（保留首次原始备份），并保留其他条目、注释与行尾风格。
- 写入 hosts 需要权限：Windows 请以管理员身份运行终端；Linux/macOS 使用 `sudo`。写入失败不会改动 hosts。
- 默认域名是 `api.starss.cc`；如需处理其他域名，请用 `--host` 指定。请确认目标域名已接入 Cloudflare，否则会提示没有可用 IP。

## 使用 Agent Skill

`starss-cli -skill` 会输出内嵌的 [skill.md](skill.md)，可直接保存给 Agent 使用：

```bash
starss-cli -skill > SKILL.md
```

## 可用图像模型

默认模型为 `openai-upscale/gpt-image-2.6`（1K/2K/4K）。运行 `starss-cli --help` 时会实时请求网关公开的 `/api/pricing`，列出当前可用的图像模型；也可以用 `--model` 或 `STARSS_IMAGE_MODEL` 切换为网关提供的其他图像模型。请求失败或超时时会退回显示默认模型提示，不会阻塞帮助输出。

## 常见问题

- **提示 `环境变量 STARSS_API_KEY 未设置`**：按“配置”一节设置环境变量，或使用 `--api-key`。
- **API 返回 401**：检查 API Key 是否正确、是否已复制完整，以及是否在 Starss API 控制台启用。
- **图编辑提示缺少图片**：图编辑必须至少传入一张 `--image`（或 `-i`）。
- **提示 `--size` 与分辨率/比例冲突**：`--size` 与 `--resolution`/`--ratio` 只能选一种方式。
- **视频时长报错**：`video` 的 `--duration` 必须是 1–15 整数秒；`upscale` 的 `--duration` 可省略或填接近源视频时长的正数。
- **视频任务失败或超时**：确认分组/模型可用；任务已提交时用 `--task-id <任务ID>` 继续查询和下载，不要重复提交。
- **视频下载为空或失败**：确认任务状态为 completed，并且当前 API Key 与提交任务的 Key 相同。
- **无法写入 hosts**：请使用管理员/root 权限运行，或用 `--hosts` 指定可写文件。
- **生成的图片规格不符合预期**：确认 `--resolution`、`--ratio` 与 `--size` 没有混用。

## 开发与测试

```bash
# 单元测试 + 本地 mock 端到端测试（默认不访问真实网关）
go test -v ./...

# 可选：真实网关联调测试（会产生少量 API 费用）
STARSS_API_KEY=sk-xxx STARSS_LIVE_TEST=1 go test -v -run TestLive ./...
```

项目结构：

- `main.go`：入口、全局帮助、参数解析。
- `image.go`：文生图与图编辑请求、尺寸换算、PNG 保存。
- `video.go`：H3 视频生成、auto-hd 视频超分、轮询与 MP4 下载。
- `video_test.go`：视频命令单元测试与本地 mock 端到端测试。
- `cf.go`：Cloudflare 候选 IP 测速与 hosts 写入。
- `models.go`：从 `/api/pricing` 动态读取图像模型列表。
- `skill.md`：内嵌 Agent Skill 指南。
- `cf_ranges.txt`：Cloudflare IPv4 段快照。

## 相关链接

- [Starss API 控制台](https://api.starss.cc/)
- [Starss API 文档](https://api.starss.cc/docs)
- [starss-cli 文档（CLI 章节）](https://api.starss.cc/docs#cli)
- [GitHub 仓库](https://github.com/jixishi/starss-cli)
