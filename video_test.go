package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestVideoEndToEnd(t *testing.T) {
	var gotAuth, gotPath string
	var gotBody videoCreateRequest
	var polls atomic.Int32
	videoBytes := []byte("\x00\x00\x00\x18ftypmp42fake-video-data")
	srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &gotBody); err != nil {
				t.Errorf("解析创建请求失败: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"task_h3","object":"video","model":"MiniMax-H3","status":"queued","progress":0,"created_at":123}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/task_h3":
			w.Header().Set("Content-Type", "application/json")
			if polls.Add(1) == 1 {
				_, _ = io.WriteString(w, `{"id":"task_h3","object":"video","model":"MiniMax-H3","status":"in_progress","progress":50,"created_at":123}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"task_h3","object":"video","model":"MiniMax-H3","status":"completed","progress":100,"created_at":123,"completed_at":456}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/task_h3/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(videoBytes)
		default:
			http.NotFound(w, r)
		}
	})
	dir := t.TempDir()
	res := runCli(t, dir, []string{
		"video", "一只红色小球缓慢滚过白色桌面",
		"--model", "MiniMax-H3",
		"--resolution", "2K",
		"--duration", "3",
		"--ratio", "16:9",
		"--image", "https://cdn.example/first.png",
		"--last-image", "https://cdn.example/last.png",
		"-o", "ball.mp4",
		"--poll-interval", "1ms",
		"--timeout", "5s",
	}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
	}
	if gotAuth != "Bearer sk-test" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotBody.Model != "MiniMax-H3" || gotBody.Prompt != "一只红色小球缓慢滚过白色桌面" || gotBody.Resolution != "2K" || gotBody.Duration == nil || *gotBody.Duration != 3 {
		t.Errorf("请求体不符: %+v", gotBody)
	}
	if gotBody.Metadata == nil || gotBody.Metadata.Ratio != "16:9" || gotBody.Metadata.FirstFrameImage != "https://cdn.example/first.png" || gotBody.Metadata.LastFrameImage != "https://cdn.example/last.png" {
		t.Errorf("metadata 不符: %+v", gotBody.Metadata)
	}
	wantPath := filepath.Join(dir, "ball.mp4")
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("读取输出视频失败: %v", err)
	}
	if string(data) != string(videoBytes) {
		t.Errorf("视频内容不符")
	}
	if !strings.Contains(res.stdout, "✅ 已保存: "+wantPath) || !strings.Contains(res.stdout, "task_h3") {
		t.Errorf("stdout 缺少保存信息: %s", res.stdout)
	}
	if polls.Load() < 2 {
		t.Errorf("应至少轮询两次，实际 %d", polls.Load())
	}
	_ = gotPath
}

func TestVideoMinimax1440pDefaultAndNoWait(t *testing.T) {
	var gotBody videoCreateRequest
	var queries atomic.Int32
	srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"task_1440","object":"video","model":"minimax-h3-1440p","status":"queued","progress":0}`)
		default:
			queries.Add(1)
			http.NotFound(w, r)
		}
	})
	dir := t.TempDir()
	res := runCli(t, dir, []string{"video", "海边日落", "--model", "minimax-h3-1440p", "--duration", "5", "--no-wait", "-o", "sunset.mp4"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL + "/v1"})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
	}
	if gotBody.Model != "minimax-h3-1440p" || gotBody.Resolution != "1440P" || gotBody.Duration == nil || *gotBody.Duration != 5 {
		t.Errorf("请求体不符: %+v", gotBody)
	}
	if queries.Load() != 0 {
		t.Errorf("--no-wait 不应轮询/下载，实际请求 %d 次", queries.Load())
	}
	if !strings.Contains(res.stdout, "task_1440") || !strings.Contains(res.stdout, "--task-id task_1440") {
		t.Errorf("stdout 缺少任务提示: %s", res.stdout)
	}
	if _, err := os.Stat(filepath.Join(dir, "sunset.mp4")); !os.IsNotExist(err) {
		t.Errorf("--no-wait 不应生成输出文件")
	}
}

func TestUpscaleEndToEnd(t *testing.T) {
	var gotBody videoCreateRequest
	videoBytes := []byte("fake-upscaled-mp4")
	srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"task_hd","object":"video","model":"auto-hd","status":"queued","progress":0}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/task_hd":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"task_hd","object":"video","model":"auto-hd","status":"completed","progress":100}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/task_hd/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(videoBytes)
		default:
			http.NotFound(w, r)
		}
	})
	dir := t.TempDir()
	res := runCli(t, dir, []string{
		"upscale", "https://cdn.example/source.mp4",
		"--duration", "3.5",
		"-o", "hd.mp4",
		"--poll-interval", "1ms",
		"--timeout", "5s",
	}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
	}
	if gotBody.Model != "auto-hd" || gotBody.VideoURL != "https://cdn.example/source.mp4" || gotBody.Resolution != "2k" || gotBody.Duration == nil || *gotBody.Duration != 3.5 {
		t.Errorf("upscale 请求体不符: %+v", gotBody)
	}
	data, err := os.ReadFile(filepath.Join(dir, "hd.mp4"))
	if err != nil || string(data) != string(videoBytes) {
		t.Fatalf("输出视频不符 err=%v", err)
	}
	if !strings.Contains(res.stdout, "✅ 已保存: "+filepath.Join(dir, "hd.mp4")) {
		t.Errorf("stdout 缺少保存信息: %s", res.stdout)
	}
}

func TestVideoTaskIDResume(t *testing.T) {
	var postCount atomic.Int32
	videoBytes := []byte("resumed-video")
	srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			postCount.Add(1)
			http.Error(w, "should not post", http.StatusInternalServerError)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/task_resume":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"task_resume","object":"video","model":"MiniMax-H3","status":"completed","progress":100}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/task_resume/content":
			_, _ = w.Write(videoBytes)
		default:
			http.NotFound(w, r)
		}
	})
	dir := t.TempDir()
	res := runCli(t, dir, []string{"video", "--task-id", "task_resume", "-o", "resume.mp4", "--poll-interval", "1ms", "--timeout", "5s"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
	}
	if postCount.Load() != 0 {
		t.Errorf("--task-id 不应提交新任务")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "resume.mp4")); err != nil || string(data) != string(videoBytes) {
		t.Fatalf("输出视频不符 err=%v", err)
	}
}

func TestVideoValidationErrors(t *testing.T) {
	srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("校验失败的请求不应发到服务端: %s %s", r.Method, r.URL.Path)
		http.Error(w, "unexpected", http.StatusInternalServerError)
	})
	env := map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"non-integer duration", []string{"video", "x", "--duration", "2.5"}, "1 到 15 之间的整数"},
		{"duration too long", []string{"video", "x", "--duration", "16"}, "1 到 15 之间的整数"},
		{"auto-hd via video", []string{"video", "x", "--model", "auto-hd"}, "upscale"},
		{"1440p wrong resolution", []string{"video", "x", "--model", "minimax-h3-1440p", "--resolution", "2K"}, "仅支持 1440P"},
		{"unsupported resolution", []string{"video", "x", "--resolution", "4K"}, "不支持的分辨率"},
		{"empty prompt", []string{"video", "--duration", "5"}, "请提供"},
		{"upscale http", []string{"upscale", "http://cdn.example/a.mp4"}, "HTTPS"},
		{"upscale bad resolution", []string{"upscale", "https://cdn.example/a.mp4", "--resolution", "4k"}, "仅支持 2k"},
		{"upscale zero duration", []string{"upscale", "https://cdn.example/a.mp4", "--duration", "0"}, "大于 0"},
		{"bad output ext", []string{"video", "x", "-o", "out.avi"}, ".mp4"},
		{"task-id with no-wait", []string{"video", "--task-id", "t", "--no-wait"}, "不能同时使用"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runCli(t, t.TempDir(), tc.args, env)
			if res.exitCode == 0 {
				t.Fatalf("期望失败，stdout=%s", res.stdout)
			}
			if !strings.Contains(res.stderr, tc.want) {
				t.Errorf("stderr 应包含 %q，实际: %s", tc.want, res.stderr)
			}
		})
	}
}

func TestVideoHelperFunctions(t *testing.T) {
	res, err := normalizeVideoResolution("768p")
	if err != nil || res != "768P" {
		t.Errorf("normalizeVideoResolution(768p) = %q, %v", res, err)
	}
	if _, err := normalizeVideoResolution("4K"); err == nil {
		t.Errorf("4K 应报错")
	}
	if err := validateH3Duration(1); err != nil {
		t.Errorf("duration 1 应有效: %v", err)
	}
	if err := validateH3Duration(15); err != nil {
		t.Errorf("duration 15 应有效: %v", err)
	}
	if err := validateH3Duration(0); err == nil {
		t.Errorf("duration 0 应无效")
	}
	if err := validateUpscaleDuration(0.5); err != nil {
		t.Errorf("upscale duration 0.5 应有效: %v", err)
	}
	if err := validateUpscaleDuration(86401); err == nil {
		t.Errorf("upscale duration 86401 应无效")
	}
	if got := normalizeVideoRatio("16／9"); got != "16:9" {
		t.Errorf("normalizeVideoRatio(16／9) = %q", got)
	}
	if got := normalizeVideoRatio("Adaptive"); got != "adaptive" {
		t.Errorf("normalizeVideoRatio(Adaptive) = %q", got)
	}
	now := time.Date(2026, 12, 22, 17, 30, 5, 0, time.Local)
	path, err := planVideoOutputPath("", now)
	if err != nil || path != "video-20261222-173005.mp4" {
		t.Errorf("default output = %q, %v", path, err)
	}
	dir := t.TempDir()
	path, err = planVideoOutputPath(dir, now)
	if err != nil || path != filepath.Join(dir, "video-20261222-173005.mp4") {
		t.Errorf("dir output = %q, %v", path, err)
	}
	if _, err := planVideoOutputPath("out.mov", now); err == nil {
		t.Errorf("非 mp4 扩展名应报错")
	}
	var progress progressNumber
	if err := json.Unmarshal([]byte(`"55%"`), &progress); err != nil || float64(progress) != 55 {
		t.Errorf("progress 字符串解析失败: %v %v", progress, err)
	}
}
