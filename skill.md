---
name: starss-image-cli
description: 使用 starss-cli 调用 Starss API 的标准 OpenAI 图像接口进行文生图和图编辑，以及测试 Cloudflare 优选 IP 并写入 hosts；当用户要求生成图片、画图、改图、换背景、局部编辑、风格转换、多参考图合成、Cloudflare 优选 IP 或 hosts 加速时使用。
---

# Starss 图像 CLI（starss-cli）

`starss-cli` 封装 Starss API 的两个标准 OpenAI 兼容图像接口：

- 文生图：`POST /v1/images/generations`（JSON）
- 图编辑：`POST /v1/images/edits`（multipart/form-data）

接口返回 `b64_json`，CLI 会自动解码、校验并保存为本地 PNG 文件。

## 何时使用

- 用户要求生成图片、画图、文生图、海报、插画、封面、头像、壁纸、产品图等。
- 用户要求修改已有图片：换背景、改颜色、增删元素、局部重绘、风格转换、参考图改图、多图合成等。
- 用户明确要求“用 Starss 生图 / 编辑图片”或要求调用 `starss-cli`。
- 用户要求测试 Cloudflare 优选 IP、优化网关域名解析或写入 hosts。
- 不适用：视频、音频、对话；图像接口只做文生图和图编辑，另有 `cf` 子命令处理 Cloudflare 优选 IP。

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

# Cloudflare 优选 IP 并写入 hosts
starss-cli cf [选项]

# 查看内嵌指南 / 全局帮助 / 子命令帮助
starss-cli -skill
starss-cli --help
starss-cli image --help
starss-cli edit --help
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

- 文生图和图编辑按张计费，不要重复提交相同请求，不要无意义地批量生成。
- 图编辑的 `--image` 必须是本地可读文件路径；多张参考图重复传 `--image`，CLI 会用 `image[]` 字段提交。
- `--mask` 必须是 PNG，且与输入图尺寸一致；透明区域表示要编辑的位置。
- `--quality` 会原样传给 API；模型不支持该档位时由 API 报错，按 stderr 反馈处理。
- 不要修改或绕过 CLI 对 `.png` 输出、数量 1–10、比例/分辨率枚举的校验。
