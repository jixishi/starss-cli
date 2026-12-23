---
name: starss-cli
description: 使用 starss-cli 调用 Starss API：标准 OpenAI 图像接口（文生图、图编辑）、H3 视频生成与 auto-hd 超分（OpenAI 视频接口 /v1/videos），以及测试 Cloudflare 优选 IP 并写入 hosts；当用户要求生成图片、改图、生成视频、视频超分 1440P、Cloudflare 优选 IP 或 hosts 加速时使用。
---

# Starss API CLI（starss-cli）

`starss-cli` 封装 Starss API 的兼容接口：

- 文生图：`POST /v1/images/generations`（JSON）
- 图编辑：`POST /v1/images/edits`（multipart/form-data）
- H3 视频生成：`POST /v1/videos` → `GET /v1/videos/{id}` → `GET /v1/videos/{id}/content`
- auto-hd 视频超分：同样走 OpenAI 视频接口，模型为 `auto-hd`

图像接口返回 `b64_json`，CLI 会自动解码、校验并保存为本地 PNG 文件；长耗时生图/图编辑由服务端自动发送保活心跳，CLI 会持续等待并正确解析最终 JSON（默认超时 15 分钟，可用 `--timeout` 调整）；视频任务由 CLI 自动轮询并下载保存为本地 MP4 文件。

## 何时使用

- 用户要求生成图片、画图、文生图、海报、插画、封面、头像、壁纸、产品图等。
- 用户要求修改已有图片：换背景、改颜色、增删元素、局部重绘、风格转换、参考图改图、多图合成等。
- 用户要求生成视频、文生视频、图生视频、H3 视频、1440P 视频，或把已有视频超分到 1440P/2K。
- 用户明确要求“用 Starss 生图 / 编辑图片 / 生成视频 / 视频超分”或要求调用 `starss-cli`。
- 用户要求测试 Cloudflare 优选 IP、优化网关域名解析或写入 hosts。
- 不适用：纯音频生成、对话补全；本 CLI 只处理图像、视频和 Cloudflare hosts，另有 `cf` 子命令处理 Cloudflare 优选 IP。

## 前置条件

- 可执行文件：`starss-cli`（Windows 上为 `starss-cli.exe`）。
- 必填环境变量：`STARSS_API_KEY`（也兼容 `NEWAPI_API_KEY`；或使用 `--api-key` 参数）。
- 默认 API 根地址：`https://api.starss.cc/v1`，可用 `STARSS_BASE_URL` 或 `--base-url` 覆盖。
- 默认模型：`openai-upscale/gpt-image-2.6`，可用 `--model` 或 `STARSS_IMAGE_MODEL` 覆盖。
- 不要把 API Key 写进提示词、输出文件或给用户的回复中。

## 命令速查

```bash
# 文生图
starss-cli image "<提示词>" [选项]

# 图编辑（至少一张输入图）
starss-cli edit "<编辑要求>" --image <输入图> [--image <参考图2> ...] [--mask <蒙版.png>] [选项]

# H3 视频生成（提示词，默认模型 MiniMax-H3）
starss-cli video "<提示词>" [--model MiniMax-H3|minimax-h3-1440p] [--resolution 768P|2K|1440P] [--duration 5] [选项]

# 已有视频自动 1440P 超分（auto-hd）
starss-cli upscale <视频URL> [--duration 秒] [-o out.mp4] [选项]

# Cloudflare 优选 IP 并写入 hosts
starss-cli cf [选项]

# 查看内嵌指南 / 全局帮助 / 子命令帮助
starss-cli -skill
starss-cli --help
starss-cli image --help
starss-cli edit --help
starss-cli video --help
starss-cli upscale --help
starss-cli cf --help
```

提示词可以写成第一个位置参数，也可以用 `-p` / `--prompt` 传入；包含空格、引号或中文标点时请用引号包裹。

## 选项

| 选项 | 说明 |
| --- | --- |
| `-o, --output <路径|目录>` | 输出 PNG 路径或目录；不传时在当前目录生成 `image-YYYYMMDD-HHMMSS.png` |
| `-m, --model <模型>` | 图像模型，默认 `openai-upscale/gpt-image-2.6` |
| `-n <数量>` | 生成数量，1–10，默认 1 |
| `--resolution <1K|2K|4K>` | 分辨率档位；与 `--ratio` 配合换算成像素尺寸 |
| `--ratio <比例>` | 画面比例，支持 15 种（见下表） |
| `--size <WxH|auto>` | 直接传给 API 的 `size`；与 `--resolution`/`--ratio` 互斥 |
| `-q, --quality <档位>` | 可选画质，原样传给 API，例如 `low`、`medium`、`high`、`auto` |
| `-i, --image <文件>` | 仅图编辑：输入图片路径，可重复传入多张参考图 |
| `--mask <文件>` | 仅图编辑：蒙版 PNG，透明区域表示要编辑的位置 |
| `--api-key <key>` | 可选，覆盖环境变量中的 API Key |
| `--base-url <url>` | 可选，覆盖 API 根地址（默认已含 `/v1`） |
| `--timeout <时长>` | 可选，请求与生成等待超时，默认 `15m` |

## 尺寸：分辨率 + 比例

`--resolution` 与 `--ratio` 组合时，CLI 会换算成标准 OpenAI `size` 字段的 `宽x高` 像素值发送：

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
- 图编辑只给 `--resolution`：尽量沿用第一张输入图的画面比例（取最接近的支持比例）；无法读取比例时要求同时指定 `--ratio`。
- 两者都不给：不发送 `size`，由模型决定（文生图通常为 1K/1:1，图编辑通常沿用输入图尺寸）。
- 直接给 `--size`：原样传给 API，可写 `2048x1152`、`auto` 等；不要与 `--resolution`/`--ratio` 同时使用。

## 视频命令（H3 / auto-hd）

### video — H3 视频生成

```bash
starss-cli video "<提示词>" [选项]
```

- 模型：`MiniMax-H3`（默认，支持 `768P`、`2K`、`1440P`）或 `minimax-h3-1440p`（固定 `1440P` 自动超分流程）。
- 时长：`--duration` 为 1–15 的整数秒，默认 5。
- 分辨率：`--resolution` 可选 `768P`、`2K`、`1440P`；不指定时按模型默认（`MiniMax-H3` 默认 768P，`minimax-h3-1440p` 固定 1440P）。`1440P`/`minimax-h3-1440p` 为生成 + 超分两阶段，按秒计费。
- 比例：`--ratio` 可选 `16:9`、`9:16`、`adaptive` 等；纯文本未指定时默认 `16:9`。
- 首尾帧：`--image <URL>` 传首帧图片 URL，`--last-image <URL>` 传尾帧图片 URL（用于图生视频；需可公开访问的 URL）。
- 输出：`-o/--output <out.mp4>` 指定 mp4 路径或目录；不指定时生成 `video-YYYYMMDD-HHMMSS.mp4`。
- `--no-wait`：只提交任务并打印任务 ID，不等待完成；`--task-id <任务ID>`：跳过提交，继续轮询已有任务并下载。
- 轮询参数：`--poll-interval` 默认 5s，`--timeout` 默认 30m。

```bash
# 768P 文本生成视频
starss-cli video "一只红色小球缓慢滚过白色桌面，镜头固定" --resolution 768P --duration 5 -o ball.mp4

# 自动 1440P 两阶段
starss-cli video "海边日落延时摄影" --model minimax-h3-1440p --duration 5 -o sunset.mp4

# 2K/1440P + 首帧图片
starss-cli video "镜头缓缓推进，人物微笑" --resolution 1440P --duration 3 --image https://cdn.example/first.png -o shot.mp4

# 只提交，稍后继续
starss-cli video "城市夜景延时" --no-wait -o city.mp4
starss-cli video --task-id <任务ID> -o city.mp4
```

### upscale — 已有视频独立超分（auto-hd）

```bash
starss-cli upscale <视频URL> [--duration 秒] [--resolution 2k] [-o out.mp4] [选项]
```

- 模型固定使用 `auto-hd`；源视频必须是可公开读取的 HTTPS 地址（不能是本机路径或需要登录的地址）。
- `--duration` 可选，可带小数、最长 86400 秒；建议填写接近源视频的实际时长，省略时服务端按 60 秒提示占位，最终按成品实际秒数结算。
- `--resolution` 当前仅支持 `2k`（成品目标 1440P，如 16:9 为 2560×1440）。
- 完成后 CLI 自动下载并保存 MP4，打印 `✅ 已保存: <绝对路径> (MP4, ..., 任务: <id>)`。

```bash
starss-cli upscale https://example.com/source.mp4 --duration 3 -o hd.mp4
```

- 视频任务在提交后异步执行，可能需要数分钟；遇到网络/API 错误时把 stderr 如实告诉用户，不要重复提交同一任务（避免重复计费）。
- 需要中断后恢复时，用 `--task-id` 继续轮询并下载，不要重新生成。

## 输出文件

- 每张成功保存的图片在 stdout 打印一行：`✅ 已保存: <绝对路径> (<宽>x<高>, PNG)`；有 `revised_prompt` 时额外打印 `📝 优化提示词: ...`。
- 默认输出到当前目录的 `image-YYYYMMDD-HHMMSS.png`；`-n` 大于 1 时自动追加 `-1`、`-2` 等序号。
- `-o out.png` 且只生成 1 张时写入 `out.png`；生成多张时写入 `out-1.png`、`out-2.png`……
- `-o` 指向已存在的目录或以 `/`、`\` 结尾时，按默认文件名写入该目录；父目录不存在会自动创建。
- 输出必须是 `.png` 扩展名（省略扩展名时自动补 `.png`）；非 PNG 扩展名会报错。
- 返回数据若实际是 JPEG/GIF，会自动转换为真正的 PNG；PNG 则原样保存。
- 从 stdout 中解析 `✅ 已保存:` 后面的绝对路径；不要猜测或编造输出路径。

## 错误与退出码

- 成功：退出码 0。
- 失败：退出码 1，错误信息输出到 stderr；不会生成半成品 PNG（所有图片先全部解码校验，再统一写入）。
- 常见错误：未设置 API Key、缺少提示词、图编辑未提供 `--image`、分辨率/比例不支持、`--size` 与分辨率/比例同时使用、数量不在 1–10、输入文件不存在、API 返回非 2xx、返回的不是 `b64_json`、base64/图像数据无效。
- 遇到 API 报错时，把 stderr 中的错误信息如实告诉用户并停止，不要假装成功，也不要反复重试产生重复计费。

## 推荐工作流

1. 判断任务：纯文字生成图片用 `image`；基于已有图片修改用 `edit`。
2. 写清楚提示词：主体、场景、构图、光线、风格、画质；需要图中文字时用引号注明原文和位置。
3. 选尺寸：用户未指定时不要强行指定；可按用途选：头像/方图 `--ratio 1:1`，横屏壁纸 `16:9`，竖屏 `9:16`，海报 `4:3` 或 `3:4`；需要更高清用 `--resolution 2K` 或 `4K`。
4. 选输出：给明确的 `-o` 路径（例如 `-o output/cover.png`），避免覆盖重要文件；需要多张时用 `-n`。
5. 执行命令并检查退出码；从 stdout 读取 `✅ 已保存:` 行的绝对路径。
6. 用图片查看工具打开生成的 PNG，确认内容符合用户要求后再回复。
7. 回复用户：给出保存路径、实际像素尺寸、使用的模型；必要时简要说明提示词或优化提示词。

## 示例

```bash
# 默认模型文生图
starss-cli image "一只穿粉色牛仔裙的白色小猫，柔和日光，细节丰富" -o cat.png

# 2K 16:9 横屏
starss-cli image "赛博朋克城市夜景，霓虹灯，雨后街道" --resolution 2K --ratio 16:9 -o city.png

# 4K 竖屏海报
starss-cli image "极简香水广告海报，留白构图" --resolution 4K --ratio 9:16 -n 2 -o posters/poster.png

# 直接指定像素尺寸
starss-cli image "产品静物摄影" --size 2048x1152 -o product.png

# 单图编辑
starss-cli edit "把背景换成雪山日落" --image photo.png --resolution 2K --ratio 16:9 -o snowy.png

# 带蒙版局部编辑
starss-cli edit "在透明区域添加一只小猫" --image room.png --mask room-mask.png -o room-cat.png

# 多参考图编辑
starss-cli edit "把图1的人物放进图2的场景，保持人物外貌" --image person.png --image scene.png -o merged.png

# 指定模型
starss-cli image "水彩风格的江南水乡" --model gemini/nano-banana-pro --resolution 2K --ratio 4:3 -o jiangnan.png
```

## 可用图像模型

默认模型：`openai-upscale/gpt-image-2.6`。完整图像模型列表由 `starss-cli --help` 动态获取（来自网关公开 `/api/pricing`），也可用 `--model` 指定任意模型。不确定用哪个时使用默认模型；用户指定模型或分组时按用户的来。

## 附加功能：Cloudflare 优选 IP 写入 hosts

```bash
# 只测速并打印结果，不写入 hosts
starss-cli cf --dry-run

# 测速并写入系统 hosts（默认域名 `api.starss.cc`）
starss-cli cf

# 指定要写入 hosts 的域名（例如用户要求 api.statss.cc 时）
starss-cli cf --host api.statss.cc

# 调整采样数量、并发和超时
starss-cli cf --samples 1024 --concurrency 48 --timeout 3s
```

- 默认从 Cloudflare 官方 IPv4 段（`https://www.cloudflare.com/ips-v4`，失败时用内置快照）均匀采样，默认 512 个候选 IP。
- 对每个候选 IP 直连 443 端口，使用目标域名做 TLS SNI/证书校验，并请求 `https://<host>/api/status`；HTTP 状态码 200–399 视为可用，按总耗时排序。
- 初测后对前 `--top`（默认 5）个候选各复测 3 次取中位数，最低者作为优选 IP。
- 写入 hosts 的格式是带标记的幂等块：

```text
# >>> starss-cli cf-best >>>
<优选IP> <host>
# <<< starss-cli cf-best <<<
```

- 写入前备份原 hosts 为 `<hosts>.starss-cli.bak`；保留其他条目、注释与行尾风格，并移除其他位置对同一域名的旧映射，重复运行只保留一个标记块。
- 需要 hosts 写权限（Windows 管理员终端；Linux/macOS 用 sudo）。写入失败时退出码 1 且不修改文件。
- 常用选项：`--host <域名>`、`--hosts <文件>`、`--samples N`（1–4096）、`--concurrency N`（1–256）、`--timeout 3s`、`--port 443`、`--path /api/status`、`--dry-run`、`--top N`（1–20）、`--candidates <文件>`（每行一个 IP）、`--ranges-file <文件>`（每行一个 CIDR）。
- 测速会连接多个 Cloudflare IP，耗时约几秒到几十秒；`--dry-run` 不会改 hosts。修改真实系统 hosts 前先与用户确认目标域名。

## 注意事项

- 文生图和图编辑按张计费；H3 视频按秒计费，1440P/auto 1440P 为生成+超分两阶段、auto-hd 独立超分按成品实际秒数计费，不要重复提交相同请求或无意义批量生成。
- H3 视频时长只能是 1–15 的整数秒；`minimax-h3-1440p` 只能使用 1440P；`auto-hd` 源视频必须是 HTTPS 地址。
- 图编辑的 `--image` 必须是本地可读文件路径；多张参考图重复传 `--image`，CLI 会用 `image[]` 字段提交。
- `--mask` 必须是 PNG，且与输入图尺寸一致；透明区域表示要编辑的位置。
- `--quality` 会原样传给 API；模型不支持该档位时由 API 报错，按 stderr 反馈处理。
- 不要修改或绕过 CLI 对 `.png` 输出、数量 1–10、比例/分辨率枚举的校验。
