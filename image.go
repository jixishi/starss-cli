package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const responseFormatB64 = "b64_json"

const defaultImageTimeout = 15 * time.Minute

const supportedRatios = "1:1、3:2、2:3、4:3、3:4、5:4、4:5、16:9、9:16、2:1、1:2、21:9、9:21、3:1、1:3"

type sizePreset struct {
	ratio string
	sizes map[string][2]int
}

var sizePresets = []sizePreset{
	{"1:1", map[string][2]int{"1K": {1024, 1024}, "2K": {2048, 2048}, "4K": {2880, 2880}}},
	{"3:2", map[string][2]int{"1K": {1536, 1024}, "2K": {2048, 1360}, "4K": {3520, 2336}}},
	{"2:3", map[string][2]int{"1K": {1024, 1536}, "2K": {1360, 2048}, "4K": {2336, 3520}}},
	{"4:3", map[string][2]int{"1K": {1024, 768}, "2K": {2048, 1536}, "4K": {3312, 2480}}},
	{"3:4", map[string][2]int{"1K": {768, 1024}, "2K": {1536, 2048}, "4K": {2480, 3312}}},
	{"5:4", map[string][2]int{"1K": {1280, 1024}, "2K": {2560, 2048}, "4K": {3216, 2576}}},
	{"4:5", map[string][2]int{"1K": {1024, 1280}, "2K": {2048, 2560}, "4K": {2576, 3216}}},
	{"16:9", map[string][2]int{"1K": {1536, 864}, "2K": {2048, 1152}, "4K": {3840, 2160}}},
	{"9:16", map[string][2]int{"1K": {864, 1536}, "2K": {1152, 2048}, "4K": {2160, 3840}}},
	{"2:1", map[string][2]int{"1K": {2048, 1024}, "2K": {2688, 1344}, "4K": {3840, 1920}}},
	{"1:2", map[string][2]int{"1K": {1024, 2048}, "2K": {1344, 2688}, "4K": {1920, 3840}}},
	{"21:9", map[string][2]int{"1K": {2016, 864}, "2K": {2688, 1152}, "4K": {3840, 1648}}},
	{"9:21", map[string][2]int{"1K": {864, 2016}, "2K": {1152, 2688}, "4K": {1648, 3840}}},
	{"3:1", map[string][2]int{"1K": {1536, 512}, "2K": {3072, 1024}, "4K": {3840, 1280}}},
	{"1:3", map[string][2]int{"1K": {512, 1536}, "2K": {1024, 3072}, "4K": {1280, 3840}}},
}

type generationRequest struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	N              int    `json:"n,omitempty"`
	Size           string `json:"size,omitempty"`
	Quality        string `json:"quality,omitempty"`
	ResponseFormat string `json:"response_format"`
}

type editRequest struct {
	Model          string
	Prompt         string
	N              int
	Size           string
	Quality        string
	ResponseFormat string
	Images         []string
	Mask           string
}

type imageResponse struct {
	Created int64           `json:"created"`
	Data    []imageData     `json:"data"`
	Usage   json.RawMessage `json:"usage,omitempty"`
	Error   *apiError       `json:"error,omitempty"`
}

type imageData struct {
	B64JSON       string `json:"b64_json"`
	URL           string `json:"url"`
	RevisedPrompt string `json:"revised_prompt"`
}

type apiError struct {
	Message string      `json:"message"`
	Type    string      `json:"type"`
	Code    interface{} `json:"code,omitempty"`
}

type requestOptions struct {
	model      string
	prompt     string
	size       string
	resolution string
	ratio      string
	quality    string
	output     string
	apiKey     string
	baseURL    string
	timeout    time.Duration
	n          int
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type preparedImage struct {
	data      []byte
	width     int
	height    int
	converted bool
}

type savedFile struct {
	Path          string
	Width         int
	Height        int
	Converted     bool
	RevisedPrompt string
}

func newHTTPClient() *http.Client {
	return newHTTPClientWithTimeout(defaultImageTimeout)
}

func newHTTPClientWithTimeout(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultImageTimeout
	}
	return &http.Client{Timeout: timeout}
}

func normalizeBaseURL(raw string) string {
	b := strings.TrimSpace(raw)
	if b == "" {
		b = defaultBaseURL
	}
	b = strings.TrimRight(b, "/")
	if !strings.HasSuffix(strings.ToLower(b), "/v1") {
		b += "/v1"
	}
	return b
}

func normalizeRatio(raw string) string {
	r := strings.ToUpper(strings.TrimSpace(raw))
	r = strings.ReplaceAll(r, " ", "")
	r = strings.ReplaceAll(r, "：", ":")
	r = strings.ReplaceAll(r, "／", ":")
	r = strings.ReplaceAll(r, "/", ":")
	r = strings.ReplaceAll(r, "X", ":")
	r = strings.ReplaceAll(r, "×", ":")
	return r
}

func resolveSize(sizeValue, resolutionValue, ratioValue, defaultRatio string) (string, error) {
	sizeValue = strings.TrimSpace(sizeValue)
	resolutionValue = strings.ToUpper(strings.TrimSpace(resolutionValue))
	ratioRaw := strings.TrimSpace(ratioValue)
	if sizeValue != "" {
		if resolutionValue != "" || ratioRaw != "" {
			return "", errors.New("--size 不能与 --resolution 或 --ratio 同时使用")
		}
		return sizeValue, nil
	}
	if resolutionValue == "" && ratioRaw == "" {
		return "", nil
	}
	if resolutionValue == "" {
		resolutionValue = "1K"
	}
	if resolutionValue != "1K" && resolutionValue != "2K" && resolutionValue != "4K" {
		return "", fmt.Errorf("不支持的分辨率 %q；可选值: 1K、2K、4K", resolutionValue)
	}
	ratio := normalizeRatio(ratioRaw)
	if ratio == "" {
		ratio = normalizeRatio(defaultRatio)
	}
	if ratio == "" {
		return "", errors.New("无法确定画面比例，请同时指定 --ratio")
	}
	for _, p := range sizePresets {
		if p.ratio != ratio {
			continue
		}
		dims, ok := p.sizes[resolutionValue]
		if !ok {
			return "", fmt.Errorf("比例 %s 不支持分辨率 %s", ratio, resolutionValue)
		}
		return fmt.Sprintf("%dx%d", dims[0], dims[1]), nil
	}
	return "", fmt.Errorf("不支持的比例 %q；可选值: %s", ratioRaw, supportedRatios)
}

func nearestRatio(width, height int) string {
	best := ""
	bestDiff := 0.0
	actual := math.Log(float64(width) / float64(height))
	for _, p := range sizePresets {
		parts := strings.Split(p.ratio, ":")
		a, _ := strconv.Atoi(parts[0])
		b, _ := strconv.Atoi(parts[1])
		diff := math.Abs(actual - math.Log(float64(a)/float64(b)))
		if best == "" || diff < bestDiff {
			best = p.ratio
			bestDiff = diff
		}
	}
	return best
}

func detectInputRatio(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return "", false
	}
	return nearestRatio(cfg.Width, cfg.Height), true
}

func validateCount(n int) error {
	if n < minImageCount || n > maxImageCount {
		return fmt.Errorf("生成数量 -n 必须在 %d 到 %d 之间", minImageCount, maxImageCount)
	}
	return nil
}

func valueFlagNames(fs *flag.FlagSet) map[string]bool {
	names := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		type boolFlag interface{ IsBoolFlag() bool }
		if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
			return
		}
		names[f.Name] = true
	})
	return names
}

func escapeQuotes(s string) string {
	return strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(s)
}

func detectImageContentType(path string, data []byte) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	}
	if ct := http.DetectContentType(data); strings.HasPrefix(ct, "image/") {
		return ct
	}
	return "application/octet-stream"
}

func addFilePart(w *multipart.Writer, field, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取图片失败 %s: %w", path, err)
	}
	if len(data) == 0 {
		return fmt.Errorf("图片文件为空: %s", path)
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf("form-data; name=\"%s\"; filename=\"%s\"", escapeQuotes(field), escapeQuotes(filepath.Base(path))))
	header.Set("Content-Type", detectImageContentType(path, data))
	part, err := w.CreatePart(header)
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	return err
}

func buildEditBody(req editRequest) (*bytes.Buffer, string, error) {
	if len(req.Images) == 0 {
		return nil, "", errors.New("缺少要编辑的图片")
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fields := [][2]string{
		{"model", req.Model},
		{"prompt", req.Prompt},
		{"n", strconv.Itoa(req.N)},
		{"response_format", req.ResponseFormat},
	}
	if req.Size != "" {
		fields = append(fields, [2]string{"size", req.Size})
	}
	if req.Quality != "" {
		fields = append(fields, [2]string{"quality", req.Quality})
	}
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			return nil, "", err
		}
	}
	imageField := "image"
	if len(req.Images) > 1 {
		imageField = "image[]"
	}
	for _, p := range req.Images {
		if err := addFilePart(w, imageField, p); err != nil {
			return nil, "", err
		}
	}
	if req.Mask != "" {
		if err := addFilePart(w, "mask", req.Mask); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

func snippet(body []byte) string {
	s := strings.Join(strings.Fields(string(body)), " ")
	r := []rune(s)
	if len(r) > 300 {
		return string(r[:300]) + "..."
	}
	return s
}

func statusError(statusCode int, body []byte) error {
	var parsed struct {
		Error   *apiError `json:"error"`
		Message string    `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil {
		msg := parsed.Message
		typ := ""
		if parsed.Error != nil {
			if strings.TrimSpace(parsed.Error.Message) != "" {
				msg = parsed.Error.Message
			}
			typ = strings.TrimSpace(parsed.Error.Type)
		}
		if strings.TrimSpace(msg) != "" {
			if typ != "" {
				return fmt.Errorf("API 返回错误 (HTTP %d, %s): %s", statusCode, typ, msg)
			}
			return fmt.Errorf("API 返回错误 (HTTP %d): %s", statusCode, msg)
		}
	}
	return fmt.Errorf("API 返回错误 (HTTP %d): %s", statusCode, snippet(body))
}

func parseImageResponse(statusCode int, body []byte) (*imageResponse, error) {
	if statusCode < http.StatusOK || statusCode >= http.StatusMultipleChoices {
		return nil, statusError(statusCode, body)
	}
	// Long image generations may carry whitespace heartbeat bytes before
	// the JSON document (used to keep Cloudflare/proxies from timing out).
	body = bytes.TrimSpace(body)
	var resp imageResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("API 返回了无效的 JSON (HTTP %d): %v；响应: %s", statusCode, err, snippet(body))
	}
	if resp.Error != nil && strings.TrimSpace(resp.Error.Message) != "" {
		return nil, fmt.Errorf("API 返回错误: %s", resp.Error.Message)
	}
	if len(resp.Data) == 0 {
		return nil, errors.New("API 返回了空结果（data 为空）")
	}
	return &resp, nil
}

func doImageRequest(client *http.Client, req *http.Request) (*imageResponse, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	return parseImageResponse(resp.StatusCode, body)
}

func generateImages(client *http.Client, baseURL, apiKey string, req generationRequest) (*imageResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("编码请求失败: %w", err)
	}
	httpReq, err := http.NewRequest(http.MethodPost, normalizeBaseURL(baseURL)+"/images/generations", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("User-Agent", "starss-cli/1.0")
	return doImageRequest(client, httpReq)
}

func editImages(client *http.Client, baseURL, apiKey string, req editRequest) (*imageResponse, error) {
	body, contentType, err := buildEditBody(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequest(http.MethodPost, normalizeBaseURL(baseURL)+"/images/edits", body)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("User-Agent", "starss-cli/1.0")
	return doImageRequest(client, httpReq)
}

func decodeBase64Image(value string) ([]byte, error) {
	s := strings.TrimSpace(value)
	if s == "" {
		return nil, errors.New("b64_json 为空")
	}
	if strings.HasPrefix(strings.ToLower(s), "data:") {
		if idx := strings.Index(s, ","); idx >= 0 {
			s = s[idx+1:]
		}
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	data, err := base64.StdEncoding.DecodeString(s)
	if err == nil {
		return data, nil
	}
	data, rawErr := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
	if rawErr == nil {
		return data, nil
	}
	return nil, fmt.Errorf("base64 解码失败: %w", err)
}

var pngSignature = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

func preparePNG(b64 string) (*preparedImage, error) {
	raw, err := decodeBase64Image(b64)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(raw, pngSignature) {
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("PNG 数据无效: %w", err)
		}
		return &preparedImage{data: raw, width: cfg.Width, height: cfg.Height}, nil
	}
	if len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		return nil, errors.New("API 返回了 WebP 图像数据，无法仅用标准库保存为 PNG")
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("无法识别的图像数据: %w", err)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, fmt.Errorf("将 %s 转换为 PNG 失败: %w", format, err)
	}
	bounds := img.Bounds()
	return &preparedImage{data: out.Bytes(), width: bounds.Dx(), height: bounds.Dy(), converted: true}, nil
}

func defaultOutputBase(now time.Time) string {
	return "image-" + now.Format("20060102-150405")
}

func buildOutputPaths(baseNoExt, dir string, count int) []string {
	paths := make([]string, count)
	for i := 0; i < count; i++ {
		name := baseNoExt + ".png"
		if count > 1 {
			name = baseNoExt + "-" + strconv.Itoa(i+1) + ".png"
		}
		if dir != "" {
			name = filepath.Join(dir, name)
		}
		paths[i] = name
	}
	return paths
}

func anyPathExists(paths []string) bool {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func uniqueDefaultBase(dir, base string, count int) string {
	candidate := base
	for suffix := 2; ; suffix++ {
		if !anyPathExists(buildOutputPaths(candidate, dir, count)) {
			return candidate
		}
		candidate = base + "-" + strconv.Itoa(suffix)
	}
}

func validateOutputOption(output string) error {
	if strings.TrimSpace(output) == "" {
		return nil
	}
	if strings.HasSuffix(output, "/") || strings.HasSuffix(output, "\\") {
		return nil
	}
	cleaned := filepath.Clean(output)
	if info, err := os.Stat(cleaned); err == nil && info.IsDir() {
		return nil
	}
	ext := filepath.Ext(cleaned)
	if ext != "" && !strings.EqualFold(ext, ".png") {
		return fmt.Errorf("输出文件必须使用 .png 扩展名: %s", output)
	}
	return nil
}

func planOutputPaths(output string, count int, now time.Time) ([]string, error) {
	if count < 1 {
		return nil, errors.New("输出图片数量必须大于 0")
	}
	base := defaultOutputBase(now)
	if strings.TrimSpace(output) == "" {
		candidate := uniqueDefaultBase("", base, count)
		return buildOutputPaths(candidate, "", count), nil
	}
	trailingSep := strings.HasSuffix(output, "/") || strings.HasSuffix(output, "\\")
	cleaned := filepath.Clean(output)
	isDir := trailingSep
	if info, err := os.Stat(cleaned); err == nil && info.IsDir() {
		isDir = true
	}
	if isDir {
		candidate := uniqueDefaultBase(cleaned, base, count)
		return buildOutputPaths(candidate, cleaned, count), nil
	}
	ext := filepath.Ext(cleaned)
	if ext == "" {
		cleaned += ".png"
		ext = ".png"
	} else if !strings.EqualFold(ext, ".png") {
		return nil, fmt.Errorf("输出文件必须使用 .png 扩展名: %s", output)
	}
	baseNoExt := strings.TrimSuffix(cleaned, ext)
	return buildOutputPaths(baseNoExt, "", count), nil
}

func saveImages(resp *imageResponse, output string, now time.Time) ([]savedFile, error) {
	if resp == nil || len(resp.Data) == 0 {
		return nil, errors.New("API 返回了空结果（data 为空）")
	}
	prepared := make([]*preparedImage, 0, len(resp.Data))
	for i, item := range resp.Data {
		if strings.TrimSpace(item.B64JSON) == "" {
			if item.URL != "" {
				return nil, fmt.Errorf("第 %d 张图片未返回 b64_json（收到的是 URL）", i+1)
			}
			return nil, fmt.Errorf("第 %d 张图片缺少 b64_json", i+1)
		}
		img, err := preparePNG(item.B64JSON)
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片: %w", i+1, err)
		}
		prepared = append(prepared, img)
	}
	paths, err := planOutputPaths(output, len(prepared), now)
	if err != nil {
		return nil, err
	}
	saved := make([]savedFile, 0, len(prepared))
	for i, img := range prepared {
		path := paths[i]
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建输出目录失败 %s: %w", dir, err)
		}
		if err := os.WriteFile(path, img.data, 0o644); err != nil {
			return nil, fmt.Errorf("写入 PNG 失败 %s: %w", path, err)
		}
		saved = append(saved, savedFile{
			Path:          path,
			Width:         img.width,
			Height:        img.height,
			Converted:     img.converted,
			RevisedPrompt: resp.Data[i].RevisedPrompt,
		})
	}
	return saved, nil
}

func printSaved(saved []savedFile) {
	for _, s := range saved {
		abs, err := filepath.Abs(s.Path)
		if err != nil {
			abs = s.Path
		}
		format := "PNG"
		if s.Converted {
			format = "PNG，由其他格式转换"
		}
		fmt.Printf("✅ 已保存: %s (%dx%d, %s)\n", abs, s.Width, s.Height, format)
		if s.RevisedPrompt != "" {
			fmt.Printf("📝 优化提示词: %s\n", s.RevisedPrompt)
		}
	}
}

func bindRequestFlags(fs *flag.FlagSet, opts *requestOptions, promptFlag *string, promptName string) {
	fs.StringVar(promptFlag, "prompt", "", promptName+"（也可作为第一个位置参数）")
	fs.StringVar(promptFlag, "p", "", promptName+"（--prompt 的简写）")
	fs.StringVar(&opts.size, "size", "", "直接传给 API 的 size（WxH 或 auto），不能与 --resolution/--ratio 同时使用")
	fs.StringVar(&opts.resolution, "resolution", "", "分辨率档位: 1K、2K、4K")
	fs.StringVar(&opts.ratio, "ratio", "", "画面比例: "+supportedRatios)
	fs.IntVar(&opts.n, "n", defaultCount, "生成数量 (1-10)")
	fs.StringVar(&opts.output, "o", "", "输出 PNG 路径或目录（默认 image-时间戳.png）")
	fs.StringVar(&opts.output, "output", "", "输出 PNG 路径或目录（-o 的完整写法）")
	fs.StringVar(&opts.model, "m", defaultModelValue(), "图像模型")
	fs.StringVar(&opts.model, "model", defaultModelValue(), "图像模型")
	fs.StringVar(&opts.quality, "q", "", "可选画质，原样传给 API（如 low/medium/high/auto）")
	fs.StringVar(&opts.quality, "quality", "", "可选画质，原样传给 API（如 low/medium/high/auto）")
	fs.StringVar(&opts.apiKey, "api-key", "", "API Key（默认读取环境变量 "+apiKeyEnv+"）")
	fs.StringVar(&opts.baseURL, "base-url", defaultBaseURLValue(), "API 根地址")
	fs.DurationVar(&opts.timeout, "timeout", defaultImageTimeout, "请求与生成等待超时（长耗时生图由服务端自动保活）")
}

func runImage(args []string) {
	var opts requestOptions
	var promptFlag string
	fs := flag.NewFlagSet("image", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	bindRequestFlags(fs, &opts, &promptFlag, "图像描述")
	fs.Usage = func() {
		fmt.Fprintf(os.Stdout, "用法: starss-cli image \"<提示词>\" [options]\n\n")
		fmt.Fprintf(os.Stdout, "调用 POST /v1/images/generations 生成图像，b64_json 保存为本地 PNG。\n\n")
		fmt.Fprintf(os.Stdout, "尺寸换算:\n")
		fmt.Fprintf(os.Stdout, "  --resolution 与 --ratio 配合时，CLI 换算为标准 OpenAI size (WxH)。\n")
		fmt.Fprintf(os.Stdout, "  只给 --ratio 时 resolution 默认 1K；只给 --resolution 时 ratio 默认 1:1。\n")
		fmt.Fprintf(os.Stdout, "  两者都不给时不发送 size，由模型使用默认尺寸；--size 可直传任意 API 支持的写法。\n\n")
		fmt.Fprintf(os.Stdout, "支持的比例: %s\n\n", supportedRatios)
		fs.PrintDefaults()
	}
	positional, err := parseFlags(fs, args, valueFlagNames(fs))
	if err != nil {
		exitOnParseError(err)
	}
	prompt, err := resolvePrompt(promptFlag, positional)
	if err != nil {
		die(fmt.Sprintf("%v\n用法: starss-cli image \"<描述>\" [--resolution 2K --ratio 16:9] [-o out.png]", err))
	}
	if err := validateCount(opts.n); err != nil {
		die(err)
	}
	size, err := resolveSize(opts.size, opts.resolution, opts.ratio, "1:1")
	if err != nil {
		die(err)
	}
	if err := validateOutputOption(opts.output); err != nil {
		die(err)
	}
	if opts.timeout <= 0 {
		die("--timeout 必须大于 0")
	}
	opts.prompt = prompt
	opts.size = size
	key := getAPIKey(opts.apiKey)
	fmt.Println("⏳ 正在生成图像 ...")
	client := newHTTPClientWithTimeout(opts.timeout)
	resp, err := generateImages(client, opts.baseURL, key, generationRequest{
		Model:          strings.TrimSpace(opts.model),
		Prompt:         opts.prompt,
		N:              opts.n,
		Size:           opts.size,
		Quality:        strings.TrimSpace(opts.quality),
		ResponseFormat: responseFormatB64,
	})
	if err != nil {
		die(err)
	}
	saved, err := saveImages(resp, opts.output, time.Now())
	if err != nil {
		die(err)
	}
	printSaved(saved)
}

func runEdit(args []string) {
	var opts requestOptions
	var promptFlag string
	var images stringList
	var mask string
	fs := flag.NewFlagSet("edit", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	fs.Var(&images, "image", "输入图片路径，可重复传入多张参考图")
	fs.Var(&images, "i", "输入图片路径（--image 的简写）")
	fs.StringVar(&mask, "mask", "", "可选蒙版 PNG，透明区域表示要编辑的位置")
	bindRequestFlags(fs, &opts, &promptFlag, "编辑要求")
	fs.Usage = func() {
		fmt.Fprintf(os.Stdout, "用法: starss-cli edit \"<编辑要求>\" --image <输入图> [options]\n\n")
		fmt.Fprintf(os.Stdout, "调用 POST /v1/images/edits（multipart/form-data）编辑图像，b64_json 保存为本地 PNG。\n\n")
		fmt.Fprintf(os.Stdout, "尺寸换算:\n")
		fmt.Fprintf(os.Stdout, "  --resolution 与 --ratio 配合时，CLI 换算为标准 OpenAI size (WxH)。\n")
		fmt.Fprintf(os.Stdout, "  只给 --ratio 时 resolution 默认 1K；只给 --resolution 时尽量沿用第一张输入图的画面比例。\n")
		fmt.Fprintf(os.Stdout, "  两者都不给时不发送 size，由模型沿用输入图尺寸或使用默认尺寸。\n\n")
		fmt.Fprintf(os.Stdout, "支持的比例: %s\n\n", supportedRatios)
		fs.PrintDefaults()
	}
	positional, err := parseFlags(fs, args, valueFlagNames(fs))
	if err != nil {
		exitOnParseError(err)
	}
	prompt, err := resolvePrompt(promptFlag, positional)
	if err != nil {
		die(fmt.Sprintf("%v\n用法: starss-cli edit \"<编辑要求>\" --image input.png [-o out.png]", err))
	}
	if len(images) == 0 {
		die("请至少提供一张要编辑的图片（--image <路径>）\n用法: starss-cli edit \"<编辑要求>\" --image input.png -o out.png")
	}
	if err := validateCount(opts.n); err != nil {
		die(err)
	}
	defaultRatio := "1:1"
	if strings.TrimSpace(opts.size) == "" && strings.TrimSpace(opts.ratio) == "" && strings.TrimSpace(opts.resolution) != "" {
		if r, ok := detectInputRatio(images[0]); ok {
			defaultRatio = r
		} else {
			defaultRatio = ""
		}
	}
	size, err := resolveSize(opts.size, opts.resolution, opts.ratio, defaultRatio)
	if err != nil {
		die(err)
	}
	if err := validateOutputOption(opts.output); err != nil {
		die(err)
	}
	if opts.timeout <= 0 {
		die("--timeout 必须大于 0")
	}
	opts.prompt = prompt
	opts.size = size
	key := getAPIKey(opts.apiKey)
	fmt.Println("⏳ 正在编辑图像 ...")
	client := newHTTPClientWithTimeout(opts.timeout)
	resp, err := editImages(client, opts.baseURL, key, editRequest{
		Model:          strings.TrimSpace(opts.model),
		Prompt:         opts.prompt,
		N:              opts.n,
		Size:           opts.size,
		Quality:        strings.TrimSpace(opts.quality),
		ResponseFormat: responseFormatB64,
		Images:         []string(images),
		Mask:           mask,
	})
	if err != nil {
		die(err)
	}
	saved, err := saveImages(resp, opts.output, time.Now())
	if err != nil {
		die(err)
	}
	printSaved(saved)
}
