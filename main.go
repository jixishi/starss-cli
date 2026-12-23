package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
)

//go:embed skill.md
var skillFiles embed.FS

const (
	defaultBaseURL = "https://api.starss.cc/v1"
	siteURL        = "https://api.starss.cc/"
	defaultModel   = "openai-upscale/gpt-image-2.6"

	apiKeyEnv     = "STARSS_API_KEY"
	altAPIKeyEnv  = "NEWAPI_API_KEY"
	modelEnv      = "STARSS_IMAGE_MODEL"
	baseURLEnv    = "STARSS_BASE_URL"
	defaultCount  = 1
	minImageCount = 1
	maxImageCount = 10
)

var httpClient = newHTTPClient()

func die(err interface{}) {
	fmt.Fprintf(os.Stderr, "❌ %v\n", err)
	os.Exit(1)
}

func getAPIKey(flagValue string) string {
	if key := strings.TrimSpace(flagValue); key != "" {
		return key
	}
	for _, name := range []string{apiKeyEnv, altAPIKeyEnv} {
		if key := strings.TrimSpace(os.Getenv(name)); key != "" {
			return key
		}
	}
	die("环境变量 " + apiKeyEnv + " 未设置\n\n" +
		"请先设置:\n" +
		"  export STARSS_API_KEY=sk-xxx   # Linux/macOS\n" +
		"  set STARSS_API_KEY=sk-xxx      # Windows CMD\n" +
		"  $env:STARSS_API_KEY=sk-xxx     # Windows PowerShell\n\n" +
		"也可以用 --api-key 传入，或改用环境变量 " + altAPIKeyEnv + "\n" +
		"获取 API Key: " + siteURL + " → 控制台 → 令牌")
	return ""
}

func defaultModelValue() string {
	if v := strings.TrimSpace(os.Getenv(modelEnv)); v != "" {
		return v
	}
	return defaultModel
}

func defaultBaseURLValue() string {
	if v := strings.TrimSpace(os.Getenv(baseURLEnv)); v != "" {
		return v
	}
	return defaultBaseURL
}

func skillText() string {
	data, err := skillFiles.ReadFile("skill.md")
	if err != nil {
		die(fmt.Sprintf("读取内嵌 skill 失败: %v", err))
	}
	return string(data)
}

func printGlobalHelp() {
	out := `Starss API CLI — OpenAI 格式文生图/图编辑与 H3 视频生成/超分（图像 b64_json 自动保存为本地 PNG，视频自动保存为 MP4）

用法:
  starss-cli image "<提示词>" [options]                        文生图
  starss-cli edit  "<编辑要求>" --image <输入图> [options]      图编辑
  starss-cli video "<提示词>" [options]                        H3 视频生成（MiniMax-H3 / minimax-h3-1440p）
  starss-cli upscale <视频URL> [options]                       已有视频自动 1440P 超分（auto-hd）
  starss-cli cf [options]                                      测速 Cloudflare 优选 IP 并写入 hosts
  starss-cli -skill                                            输出内嵌的 Agent Skill 指南
  starss-cli <命令> --help                                     查看子命令参数

常用选项:
  -o, --output <路径|目录>   输出 PNG 路径或目录（默认 image-时间戳.png）
  -m, --model <模型>         默认 openai-upscale/gpt-image-2.6
  -n <数量>                  生成数量 1-10（默认 1）
  --resolution <1K|2K|4K>    分辨率档位
  --ratio <比例>             画面比例：1:1、16:9、9:16、4:3、3:4、3:2、2:3 等 15 种
  --size <WxH|auto>          直接传给 API 的 size（与 --resolution/--ratio 互斥）
  -q, --quality <档位>       可选画质，原样传给 API（如 low/medium/high/auto）
  --api-key <key>            可选，默认读取环境变量 STARSS_API_KEY
  --base-url <url>           可选，默认 ` + defaultBaseURL + `
  --timeout <时长>           图像/图编辑请求与等待超时（默认 15m；长耗时生图由服务端自动心跳保活）

图编辑专属选项:
  -i, --image <文件>         输入图片，可重复传入多张参考图
  --mask <文件>              可选蒙版 PNG（透明区域表示要编辑的位置）

H3 视频与超分：
  starss-cli video "<提示词>" [options]                       H3 视频生成
  starss-cli upscale <视频URL> [options]                      已有视频独立 1440P 超分（auto-hd）
  视频模型:
    MiniMax-H3             支持 768P、2K、1440P；1440P 为生成+超分两阶段
    minimax-h3-1440p       固定 1440P 自动超分流程
    auto-hd                独立超分（通过 upscale 命令）
  视频选项:
    -m, --model <模型>      MiniMax-H3 或 minimax-h3-1440p（默认 MiniMax-H3）
    --duration <秒>         H3 时长 1-15 整数（默认 5）；upscale 可选，建议接近源视频时长
    --resolution <档位>     H3: 768P、2K、1440P；upscale: 2k（固定输出 1440P）
    --ratio <比例>          H3 画面比例：16:9、9:16、adaptive 等（纯文本默认 16:9）
    --image <URL>           首帧图片 URL（H3 图生视频）
    --last-image <URL>      尾帧图片 URL（H3 图生视频）
    -o, --output <out.mp4>  输出 MP4 路径或目录（默认 video-时间戳.mp4）
    --no-wait               只提交任务，不等待完成
    --task-id <任务ID>      查询已有任务并等待、下载
    --poll-interval <时长>  轮询间隔（默认 5s）
    --timeout <时长>        等待超时（默认 30m）

Cloudflare 优选 IP（hosts）:
  starss-cli cf [options]    自动测速 Cloudflare 优选 IP 并写入 hosts（默认域名 ` + cfDefaultHost + `）
    --host <域名>            要写入 hosts 的域名，默认 ` + cfDefaultHost + `
    --dry-run                只测速不写入 hosts
    --samples N              采样数量，默认 512（1-4096）
    --concurrency N          并发数，默认 32（1-256）
    --timeout 3s             单个 IP 超时，默认 3s
    --hosts <路径>           指定 hosts 文件（默认系统 hosts）

环境变量:
  STARSS_API_KEY       必填。Starss API 令牌（也兼容 NEWAPI_API_KEY）
  STARSS_IMAGE_MODEL   可选。覆盖默认模型
  STARSS_BASE_URL      可选。覆盖 API 根地址（包含 /v1）

示例:
  starss-cli image "一只穿粉色牛仔裙的白色小猫" -o cat.png
  starss-cli image "赛博朋克城市夜景" --resolution 2K --ratio 16:9 -o city.png
  starss-cli edit "把背景换成雪景" --image photo.png -o snowy.png
  starss-cli edit "把红色圆形改成蓝色" --image a.png --resolution 1K --ratio 1:1 -n 2 -o out.png
  starss-cli video "一只红色小球缓慢滚过白色桌面，镜头固定" --resolution 768P --duration 5 -o ball.mp4
  starss-cli video "海边日落的延时摄影，镜头缓慢推进" --model minimax-h3-1440p --duration 5 -o sunset.mp4
  starss-cli upscale https://example.com/source.mp4 --duration 3 -o hd.mp4
  starss-cli cf --dry-run
  starss-cli cf
  starss-cli -skill

`
	fmt.Print(out)
	printDynamicModelList()
	fmt.Println("各子命令支持 --help 查看详细参数。")
}

func main() {
	if len(os.Args) < 2 {
		printGlobalHelp()
		return
	}
	cmd := strings.ToLower(os.Args[1])
	switch cmd {
	case "image", "img", "gen", "generate":
		runImage(os.Args[2:])
	case "edit", "edits":
		runEdit(os.Args[2:])
	case "video", "videos", "h3":
		runVideo(os.Args[2:])
	case "upscale", "video-upscale", "auto-hd", "hd":
		runUpscale(os.Args[2:])
	case "cf", "cf-best", "cfhosts":
		runCF(os.Args[2:])
	case "-skill", "--skill", "skill":
		fmt.Print(skillText())
	case "-h", "--help", "help":
		printGlobalHelp()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", cmd)
		printGlobalHelp()
		os.Exit(1)
	}
}

// splitArgs separates flags from positional arguments so that flags may appear
// before or after the prompt. valueFlags maps a flag name (without dashes) to
// whether that flag consumes the following argument.
func splitArgs(args []string, valueFlags map[string]bool) (flagArgs []string, positional []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) > 1 && arg[0] == '-' {
			flagArgs = append(flagArgs, arg)
			name := strings.TrimLeft(arg, "-")
			if strings.Contains(name, "=") {
				continue
			}
			if valueFlags[name] {
				if i+1 < len(args) {
					i++
					flagArgs = append(flagArgs, args[i])
				}
			}
			continue
		}
		positional = append(positional, arg)
	}
	return flagArgs, positional
}

func parseFlags(fs *flag.FlagSet, args []string, valueFlags map[string]bool) ([]string, error) {
	flagArgs, positional := splitArgs(args, valueFlags)
	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	return positional, nil
}

func exitOnParseError(err error) {
	if err == nil {
		return
	}
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	os.Exit(1)
}

func resolvePrompt(flagValue string, positional []string) (string, error) {
	if len(positional) > 1 {
		return "", errors.New("只接受一个位置参数作为提示词；包含空格时请用引号包裹，或用 --prompt 传入")
	}
	if strings.TrimSpace(flagValue) != "" && len(positional) > 0 {
		return "", errors.New("提示词只能提供一次：位置参数与 --prompt 不要同时使用")
	}
	prompt := flagValue
	if len(positional) == 1 {
		prompt = positional[0]
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", errors.New("请提供图像描述（位置参数或 --prompt）")
	}
	return prompt, nil
}
