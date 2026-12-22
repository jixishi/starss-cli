package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultVideoModel       = "MiniMax-H3"
	defaultVideo1440Model   = "minimax-h3-1440p"
	defaultUpscaleModel     = "auto-hd"
	defaultVideoPollEvery   = 5 * time.Second
	defaultVideoWaitTimeout = 30 * time.Minute
	videoStatusQueued       = "queued"
	videoStatusInProgress   = "in_progress"
	videoStatusCompleted    = "completed"
	videoStatusFailed       = "failed"
	videoUserAgent          = "starss-cli/1.0"
)

type videoMetadata struct {
	Ratio           string `json:"ratio,omitempty"`
	FirstFrameImage string `json:"first_frame_image,omitempty"`
	LastFrameImage  string `json:"last_frame_image,omitempty"`
}

type videoCreateRequest struct {
	Model      string         `json:"model"`
	Prompt     string         `json:"prompt,omitempty"`
	Duration   *float64       `json:"duration,omitempty"`
	Resolution string         `json:"resolution,omitempty"`
	VideoURL   string         `json:"video_url,omitempty"`
	Metadata   *videoMetadata `json:"metadata,omitempty"`
}

type progressNumber float64

func (p *progressNumber) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		*p = 0
		return nil
	}
	if strings.HasPrefix(raw, "\"") {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "%"))
		if text == "" {
			*p = 0
			return nil
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return err
		}
		*p = progressNumber(value)
		return nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return err
	}
	*p = progressNumber(value)
	return nil
}

type videoTask struct {
	ID          string         `json:"id"`
	TaskID      string         `json:"task_id,omitempty"`
	Object      string         `json:"object,omitempty"`
	Model       string         `json:"model,omitempty"`
	Status      string         `json:"status,omitempty"`
	Progress    progressNumber `json:"progress,omitempty"`
	CreatedAt   int64          `json:"created_at,omitempty"`
	CompletedAt int64          `json:"completed_at,omitempty"`
	Error       *apiError      `json:"error,omitempty"`
}

func (t *videoTask) publicID() string {
	if t == nil {
		return ""
	}
	if id := strings.TrimSpace(t.ID); id != "" {
		return id
	}
	return strings.TrimSpace(t.TaskID)
}

type videoOptions struct {
	model        string
	prompt       string
	duration     float64
	resolution   string
	ratio        string
	image        string
	lastImage    string
	videoURL     string
	output       string
	apiKey       string
	baseURL      string
	noWait       bool
	taskID       string
	pollInterval time.Duration
	timeout      time.Duration
}

func float64Pointer(v float64) *float64 { return &v }

func newVideoHTTPRequest(method, target, apiKey string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", videoUserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func readVideoJSONResponse(statusCode int, body []byte, target interface{}) error {
	if statusCode < http.StatusOK || statusCode >= http.StatusMultipleChoices {
		return statusError(statusCode, body)
	}
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("API 返回了无效的 JSON (HTTP %d): %v；响应: %s", statusCode, err, snippet(body))
	}
	return nil
}

func createVideoTask(client *http.Client, baseURL, apiKey string, body videoCreateRequest) (*videoTask, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("编码请求失败: %w", err)
	}
	req, err := newVideoHTTPRequest(http.MethodPost, normalizeBaseURL(baseURL)+"/videos", apiKey, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, statusError(resp.StatusCode, raw)
	}
	var parsed struct {
		videoTask
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("API 返回了无效的 JSON (HTTP %d): %v；响应: %s", resp.StatusCode, err, snippet(raw))
	}
	if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return nil, fmt.Errorf("API 返回错误: %s", parsed.Error.Message)
	}
	if strings.TrimSpace(parsed.Message) != "" && parsed.publicID() == "" {
		return nil, errors.New("API 返回错误: " + parsed.Message)
	}
	task := parsed.videoTask
	if task.publicID() == "" {
		return nil, errors.New("API 返回缺少任务 id")
	}
	if strings.TrimSpace(task.Status) == "" {
		task.Status = videoStatusQueued
	}
	if strings.TrimSpace(task.Model) == "" {
		task.Model = body.Model
	}
	return &task, nil
}

func getVideoTask(client *http.Client, baseURL, apiKey, taskID string) (*videoTask, error) {
	target := normalizeBaseURL(baseURL) + "/videos/" + url.PathEscape(taskID)
	req, err := newVideoHTTPRequest(http.MethodGet, target, apiKey, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("查询视频任务失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取查询响应失败: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, statusError(resp.StatusCode, raw)
	}
	var task videoTask
	if err := json.Unmarshal(raw, &task); err != nil {
		return nil, fmt.Errorf("查询响应 JSON 无效 (HTTP %d): %v；响应: %s", resp.StatusCode, err, snippet(raw))
	}
	if task.publicID() == "" {
		return nil, errors.New("查询响应缺少任务 id")
	}
	return &task, nil
}

func normalizeVideoStatus(status string) string {
	value := strings.ToLower(strings.TrimSpace(status))
	switch value {
	case "success", "succeeded":
		return videoStatusCompleted
	case "failure", "failed":
		return videoStatusFailed
	case "submitted", "pending", "not_start":
		return videoStatusQueued
	case "running", "processing":
		return videoStatusInProgress
	}
	return value
}

func videoStatusLabel(status string) string {
	switch normalizeVideoStatus(status) {
	case videoStatusQueued:
		return "queued（排队中）"
	case videoStatusInProgress:
		return "in_progress（生成中）"
	case videoStatusCompleted:
		return "completed（已完成）"
	case videoStatusFailed:
		return "failed（失败）"
	default:
		return status
	}
}

func pollVideoTask(client *http.Client, baseURL, apiKey, taskID string, interval, timeout time.Duration) (*videoTask, error) {
	if interval <= 0 {
		interval = defaultVideoPollEvery
	}
	if timeout <= 0 {
		timeout = defaultVideoWaitTimeout
	}
	deadline := time.Now().Add(timeout)
	lastStatus := ""
	lastProgress := -1
	for {
		task, err := getVideoTask(client, baseURL, apiKey, taskID)
		if err != nil {
			return nil, err
		}
		status := normalizeVideoStatus(task.Status)
		progress := int(math.Round(float64(task.Progress)))
		if progress < 0 {
			progress = 0
		}
		if status != lastStatus || progress != lastProgress {
			if status == videoStatusInProgress || status == videoStatusQueued || status == "" {
				fmt.Printf("⏳ 任务 %s: %s (%d%%)\n", taskID, videoStatusLabel(task.Status), progress)
			} else {
				fmt.Printf("⏳ 任务 %s: %s\n", taskID, videoStatusLabel(task.Status))
			}
			lastStatus, lastProgress = status, progress
		}
		switch status {
		case videoStatusCompleted:
			return task, nil
		case videoStatusFailed:
			message := "视频任务失败"
			if task.Error != nil && strings.TrimSpace(task.Error.Message) != "" {
				message = "视频任务失败: " + task.Error.Message
			} else if strings.TrimSpace(status) != "" {
				message = "视频任务失败（状态: " + status + "）"
			}
			return nil, errors.New(message)
		case videoStatusQueued, videoStatusInProgress, "":
			// 继续轮询
		default:
			// 未识别的状态继续等待，直到超时或出现终态
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("等待视频任务超时（%s），任务 ID: %s", timeout, taskID)
		}
		sleep := interval
		if sleep > remaining {
			sleep = remaining
		}
		if sleep > 0 {
			time.Sleep(sleep)
		}
	}
}

func uniqueVideoOutputPath(dir, base string) string {
	candidate := base
	for suffix := 2; ; suffix++ {
		name := candidate + ".mp4"
		path := name
		if dir != "" {
			path = filepath.Join(dir, name)
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return path
		}
		candidate = base + "-" + strconv.Itoa(suffix)
	}
}

func planVideoOutputPath(output string, now time.Time) (string, error) {
	base := "video-" + now.Format("20060102-150405")
	output = strings.TrimSpace(output)
	if output == "" {
		return uniqueVideoOutputPath("", base), nil
	}
	trailingSep := strings.HasSuffix(output, "/") || strings.HasSuffix(output, "\\")
	cleaned := filepath.Clean(output)
	isDir := trailingSep
	if info, err := os.Stat(cleaned); err == nil && info.IsDir() {
		isDir = true
	}
	if isDir {
		return uniqueVideoOutputPath(cleaned, base), nil
	}
	ext := filepath.Ext(cleaned)
	if ext == "" {
		cleaned += ".mp4"
		ext = ".mp4"
	} else if !strings.EqualFold(ext, ".mp4") {
		return "", fmt.Errorf("视频输出文件必须使用 .mp4 扩展名: %s", output)
	}
	return cleaned, nil
}

func downloadVideo(client *http.Client, baseURL, apiKey, taskID, output string) (string, int64, error) {
	target := normalizeBaseURL(baseURL) + "/videos/" + url.PathEscape(taskID) + "/content"
	req, err := newVideoHTTPRequest(http.MethodGet, target, apiKey, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("下载视频失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return "", 0, statusError(resp.StatusCode, raw)
	}
	path, err := planVideoOutputPath(output, time.Now())
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", 0, fmt.Errorf("创建输出目录失败 %s: %w", filepath.Dir(path), err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".starss-video-*.tmp")
	if err != nil {
		return "", 0, fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	size, copyErr := io.Copy(tmp, resp.Body)
	closeErr := tmp.Close()
	if copyErr != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("下载视频失败: %w", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("保存视频失败: %w", closeErr)
	}
	if size == 0 {
		_ = os.Remove(tmpName)
		return "", 0, errors.New("下载的视频内容为空")
	}
	_ = os.Remove(path)
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("写入视频失败 %s: %w", path, err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return abs, size, nil
}

func printSavedVideo(path string, size int64, taskID, model string) {
	desc := "MP4"
	if size > 0 {
		if size >= 1<<20 {
			desc = fmt.Sprintf("MP4, %.1f MB", float64(size)/(1<<20))
		} else if size >= 1<<10 {
			desc = fmt.Sprintf("MP4, %.1f KB", float64(size)/(1<<10))
		} else {
			desc = fmt.Sprintf("MP4, %d 字节", size)
		}
	}
	if strings.TrimSpace(model) != "" {
		fmt.Printf("✅ 已保存: %s (%s, 模型: %s, 任务: %s)\n", path, desc, model, taskID)
		return
	}
	fmt.Printf("✅ 已保存: %s (%s, 任务: %s)\n", path, desc, taskID)
}

func normalizeVideoResolution(raw string) (string, error) {
	value := strings.ToUpper(strings.TrimSpace(raw))
	switch value {
	case "":
		return "", nil
	case "768P", "2K", "1440P":
		return value, nil
	default:
		return "", fmt.Errorf("不支持的分辨率 %q；可选值: 768P、2K、1440P", raw)
	}
}

func validateH3VideoModel(model string) error {
	switch model {
	case defaultVideoModel, defaultVideo1440Model:
		return nil
	case defaultUpscaleModel:
		return errors.New("模型 auto-hd 用于已有视频超分，请使用：starss-cli upscale <视频URL>")
	default:
		return fmt.Errorf("不支持的视频模型 %q；可选: %s、%s；独立超分请用 starss-cli upscale", model, defaultVideoModel, defaultVideo1440Model)
	}
}

func validateH3ModelResolution(model, resolution string) error {
	if resolution == "" {
		return nil
	}
	if model == defaultVideo1440Model && resolution != "1440P" {
		return fmt.Errorf("%s 仅支持 1440P（当前传入 %s）", defaultVideo1440Model, resolution)
	}
	return nil
}

func validateH3Duration(seconds float64) error {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds != math.Trunc(seconds) || seconds < 1 || seconds > 15 {
		return fmt.Errorf("H3 视频时长 --duration 必须是 1 到 15 之间的整数秒（收到 %v）", seconds)
	}
	return nil
}

func validateUpscaleDuration(seconds float64) error {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 || seconds > 86400 {
		return fmt.Errorf("超分视频时长 --duration 必须是大于 0 且不超过 86400 的秒数（收到 %v）", seconds)
	}
	return nil
}

func normalizeVideoRatio(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	if strings.EqualFold(value, "adaptive") {
		return "adaptive"
	}
	return normalizeRatio(value)
}

func validateMediaURL(flagName, value string, requireHTTPS bool) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	lower := strings.ToLower(value)
	if requireHTTPS {
		if !strings.HasPrefix(lower, "https://") {
			return fmt.Errorf("%s 必须是 HTTPS 地址: %s", flagName, value)
		}
		return nil
	}
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return fmt.Errorf("%s 必须是 http/https URL: %s", flagName, value)
	}
	return nil
}

func bindVideoNetworkFlags(fs *flag.FlagSet, opts *videoOptions) {
	fs.StringVar(&opts.apiKey, "api-key", "", "API Key（默认读取环境变量 "+apiKeyEnv+"）")
	fs.StringVar(&opts.baseURL, "base-url", defaultBaseURLValue(), "API 根地址")
	fs.StringVar(&opts.output, "o", "", "输出 MP4 路径或目录（默认 video-时间戳.mp4）")
	fs.StringVar(&opts.output, "output", "", "输出 MP4 路径或目录（-o 的完整写法）")
	fs.BoolVar(&opts.noWait, "no-wait", false, "只提交任务，不等待完成与下载")
	fs.StringVar(&opts.taskID, "task-id", "", "查询已有任务并等待、下载（跳过提交）")
	fs.DurationVar(&opts.pollInterval, "poll-interval", defaultVideoPollEvery, "任务轮询间隔")
	fs.DurationVar(&opts.timeout, "timeout", defaultVideoWaitTimeout, "等待任务完成的最长时间")
}

func submitAndWaitVideo(client *http.Client, opts videoOptions, body videoCreateRequest, outputPath string) (string, error) {
	key := getAPIKey(opts.apiKey)
	fmt.Println("⏳ 正在提交视频任务 ...")
	task, err := createVideoTask(client, opts.baseURL, key, body)
	if err != nil {
		return "", err
	}
	taskID := task.publicID()
	model := strings.TrimSpace(task.Model)
	if model == "" {
		model = body.Model
	}
	if opts.noWait {
		fmt.Printf("✅ 任务已创建: %s (模型: %s, 状态: %s)\n", taskID, model, videoStatusLabel(task.Status))
		fmt.Printf("稍后查询并下载: starss-cli video --task-id %s -o %s\n", taskID, outputPath)
		return taskID, nil
	}
	finalTask, err := pollVideoTask(client, opts.baseURL, key, taskID, opts.pollInterval, opts.timeout)
	if err != nil {
		return taskID, err
	}
	fmt.Printf("✅ 任务 %s 已完成\n", taskID)
	savedPath, size, err := downloadVideo(client, opts.baseURL, key, taskID, outputPath)
	if err != nil {
		return taskID, err
	}
	finalModel := strings.TrimSpace(finalTask.Model)
	if finalModel == "" {
		finalModel = model
	}
	printSavedVideo(savedPath, size, taskID, finalModel)
	return taskID, nil
}

func resumeVideoTask(opts videoOptions, outputPath string) error {
	key := getAPIKey(opts.apiKey)
	finalTask, err := pollVideoTask(httpClient, opts.baseURL, key, opts.taskID, opts.pollInterval, opts.timeout)
	if err != nil {
		return err
	}
	savedPath, size, err := downloadVideo(httpClient, opts.baseURL, key, opts.taskID, outputPath)
	if err != nil {
		return err
	}
	printSavedVideo(savedPath, size, opts.taskID, strings.TrimSpace(finalTask.Model))
	return nil
}

func runVideo(args []string) {
	var opts videoOptions
	fs := flag.NewFlagSet("video", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	fs.StringVar(&opts.prompt, "prompt", "", "视频提示词（也可作为第一个位置参数）")
	fs.StringVar(&opts.prompt, "p", "", "视频提示词（--prompt 的简写）")
	fs.StringVar(&opts.model, "m", defaultVideoModel, "视频模型: MiniMax-H3 或 minimax-h3-1440p")
	fs.StringVar(&opts.model, "model", defaultVideoModel, "视频模型: MiniMax-H3 或 minimax-h3-1440p")
	fs.Float64Var(&opts.duration, "duration", 5, "视频时长（秒）：H3 为 1-15 整数，默认 5")
	fs.StringVar(&opts.resolution, "resolution", "", "输出分辨率: 768P、2K、1440P（默认按模型：MiniMax-H3 768P，minimax-h3-1440p 1440P）")
	fs.StringVar(&opts.ratio, "ratio", "", "画面比例，如 16:9、9:16、adaptive（纯文本未指定时默认 16:9）")
	fs.StringVar(&opts.image, "image", "", "首帧图片 URL（图生视频）")
	fs.StringVar(&opts.image, "i", "", "首帧图片 URL（--image 的简写）")
	fs.StringVar(&opts.lastImage, "last-image", "", "尾帧图片 URL（图生视频）")
	bindVideoNetworkFlags(fs, &opts)
	fs.Usage = func() {
		fmt.Fprintf(os.Stdout, "用法: starss-cli video \"<提示词>\" [options]\n\n")
		fmt.Fprintf(os.Stdout, "调用 Starss API 的 OpenAI 视频接口 POST /v1/videos 创建 H3 视频任务，\n")
		fmt.Fprintf(os.Stdout, "自动轮询 GET /v1/videos/{id}，完成后下载 GET /v1/videos/{id}/content 保存为 MP4。\n")
		fmt.Fprintf(os.Stdout, "也可以只提交任务（--no-wait），或用 --task-id 继续查询并下载已有任务。\n\n")
		fmt.Fprintf(os.Stdout, "模型与分辨率:\n")
		fmt.Fprintf(os.Stdout, "  %s：支持 768P、2K、1440P（1440P 为生成+超分两阶段，默认 768P，时长默认 5 秒）\n", defaultVideoModel)
		fmt.Fprintf(os.Stdout, "  %s：固定 1440P 自动超分流程（时长默认 5 秒）\n", defaultVideo1440Model)
		fmt.Fprintf(os.Stdout, "  已有视频独立超分请使用：starss-cli upscale <视频URL>\n\n")
		fs.PrintDefaults()
	}
	positional, err := parseFlags(fs, args, valueFlagNames(fs))
	if err != nil {
		exitOnParseError(err)
	}
	if opts.noWait && strings.TrimSpace(opts.taskID) != "" {
		die("--task-id 与 --no-wait 不能同时使用")
	}
	outputPath, err := planVideoOutputPath(opts.output, time.Now())
	if err != nil {
		die(err)
	}
	if strings.TrimSpace(opts.taskID) != "" {
		if len(positional) > 0 || strings.TrimSpace(opts.prompt) != "" {
			die("使用 --task-id 时不要再提供提示词")
		}
		if err := resumeVideoTask(opts, outputPath); err != nil {
			die(err)
		}
		return
	}
	prompt, err := resolvePrompt(opts.prompt, positional)
	if err != nil {
		die(fmt.Sprintf("%v\n用法: starss-cli video \"<描述>\" [--model MiniMax-H3 --resolution 768P --duration 5 -o out.mp4]", err))
	}
	model := strings.TrimSpace(opts.model)
	if model == "" {
		model = defaultVideoModel
	}
	if err := validateH3VideoModel(model); err != nil {
		die(err)
	}
	resolution, err := normalizeVideoResolution(opts.resolution)
	if err != nil {
		die(err)
	}
	if err := validateH3ModelResolution(model, resolution); err != nil {
		die(err)
	}
	if model == defaultVideo1440Model && resolution == "" {
		resolution = "1440P"
	}
	if err := validateH3Duration(opts.duration); err != nil {
		die(err)
	}
	if err := validateMediaURL("--image", opts.image, false); err != nil {
		die(err)
	}
	if err := validateMediaURL("--last-image", opts.lastImage, false); err != nil {
		die(err)
	}
	metadata := &videoMetadata{
		Ratio:           normalizeVideoRatio(opts.ratio),
		FirstFrameImage: strings.TrimSpace(opts.image),
		LastFrameImage:  strings.TrimSpace(opts.lastImage),
	}
	if metadata.Ratio == "" && metadata.FirstFrameImage == "" && metadata.LastFrameImage == "" {
		metadata = nil
	}
	body := videoCreateRequest{
		Model:      model,
		Prompt:     prompt,
		Duration:   float64Pointer(opts.duration),
		Resolution: resolution,
		Metadata:   metadata,
	}
	if _, err := submitAndWaitVideo(httpClient, opts, body, outputPath); err != nil {
		die(err)
	}
}

func runUpscale(args []string) {
	var opts videoOptions
	durationSet := false
	fs := flag.NewFlagSet("upscale", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	fs.StringVar(&opts.videoURL, "video-url", "", "要超分的源视频 HTTPS URL（也可作为位置参数）")
	fs.Func("duration", "源视频时长（秒），可选；建议接近源视频实际时长，最长 86400", func(s string) error {
		value, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return fmt.Errorf("--duration 不是有效数字: %q", s)
		}
		opts.duration = value
		durationSet = true
		return nil
	})
	fs.StringVar(&opts.resolution, "resolution", "2k", "超分参数：当前支持 2k（输出目标 1440P）")
	bindVideoNetworkFlags(fs, &opts)
	fs.Usage = func() {
		fmt.Fprintf(os.Stdout, "用法: starss-cli upscale <视频URL> [options]\n\n")
		fmt.Fprintf(os.Stdout, "调用 POST /v1/videos（model: auto-hd）将已有视频独立超分为 1440P，\n")
		fmt.Fprintf(os.Stdout, "自动轮询并下载结果保存为 MP4。源视频必须是可公开读取的 HTTPS 地址。\n\n")
		fs.PrintDefaults()
	}
	positional, err := parseFlags(fs, args, valueFlagNames(fs))
	if err != nil {
		exitOnParseError(err)
	}
	if opts.noWait && strings.TrimSpace(opts.taskID) != "" {
		die("--task-id 与 --no-wait 不能同时使用")
	}
	outputPath, err := planVideoOutputPath(opts.output, time.Now())
	if err != nil {
		die(err)
	}
	if strings.TrimSpace(opts.taskID) != "" {
		if len(positional) > 0 || strings.TrimSpace(opts.videoURL) != "" {
			die("使用 --task-id 时不要再提供视频 URL")
		}
		if err := resumeVideoTask(opts, outputPath); err != nil {
			die(err)
		}
		return
	}
	videoURL := strings.TrimSpace(opts.videoURL)
	if videoURL != "" && len(positional) > 0 {
		die("视频 URL 只能提供一次：位置参数与 --video-url 不要同时使用")
	}
	if len(positional) > 1 {
		die("只接受一个位置参数作为视频 URL；包含特殊字符时请用引号包裹，或用 --video-url 传入")
	}
	if videoURL == "" && len(positional) == 1 {
		videoURL = strings.TrimSpace(positional[0])
	}
	if videoURL == "" {
		die("请提供要超分的视频 URL\n用法: starss-cli upscale https://example.com/video.mp4 -o upscaled.mp4")
	}
	if err := validateMediaURL("视频 URL", videoURL, true); err != nil {
		die(err)
	}
	if durationSet {
		if err := validateUpscaleDuration(opts.duration); err != nil {
			die(err)
		}
	}
	resolution := strings.ToLower(strings.TrimSpace(opts.resolution))
	if resolution == "" {
		resolution = "2k"
	}
	if resolution != "2k" {
		die(fmt.Sprintf("auto-hd 的 --resolution 目前仅支持 2k（输出为 1440P，收到 %q）", opts.resolution))
	}
	body := videoCreateRequest{
		Model:      defaultUpscaleModel,
		VideoURL:   videoURL,
		Resolution: resolution,
	}
	if durationSet {
		body.Duration = float64Pointer(opts.duration)
	}
	if _, err := submitAndWaitVideo(httpClient, opts, body, outputPath); err != nil {
		die(err)
	}
}
