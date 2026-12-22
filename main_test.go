package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

var binaryPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "starss-cli-test-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	name := "starss-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binaryPath = filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", binaryPath, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "构建测试二进制失败: %v\n%s\n", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

type cliResult struct {
	stdout   string
	stderr   string
	exitCode int
}

func baseEnv() []string {
	var env []string
	for _, pair := range os.Environ() {
		idx := strings.IndexByte(pair, '=')
		if idx <= 0 {
			continue
		}
		switch pair[:idx] {
		case "STARSS_API_KEY", "NEWAPI_API_KEY", "STARSS_IMAGE_MODEL", "STARSS_BASE_URL", "STARSS_LIVE_TEST":
			continue
		}
		env = append(env, pair)
	}
	return env
}

func runCli(t *testing.T, dir string, args []string, env map[string]string) cliResult {
	t.Helper()
	cmd := exec.Command(binaryPath, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = baseEnv()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("执行 CLI 失败: %v", err)
		}
		code = ee.ExitCode()
	}
	return cliResult{stdout: stdout.String(), stderr: stderr.String(), exitCode: code}
}

func startServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func makeTestPNG(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("生成测试 PNG 失败: %v", err)
	}
	return buf.Bytes()
}

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func respondImageData(w http.ResponseWriter, items ...map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"created": time.Now().Unix(), "data": items})
}

func respondSinglePNG(w http.ResponseWriter, pngData []byte, revised string) {
	item := map[string]string{"b64_json": b64(pngData)}
	if revised != "" {
		item["revised_prompt"] = revised
	}
	respondImageData(w, item)
}

func savedPaths(stdout string) []string {
	var paths []string
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "✅ 已保存: ") {
			continue
		}
		rest := strings.TrimPrefix(line, "✅ 已保存: ")
		if idx := strings.LastIndex(rest, " ("); idx >= 0 {
			rest = rest[:idx]
		}
		paths = append(paths, rest)
	}
	return paths
}

func splitSize(t *testing.T, s string) (int, int) {
	t.Helper()
	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		t.Fatalf("尺寸格式错误: %q", s)
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		t.Fatalf("尺寸解析失败: %q", s)
	}
	return w, h
}

func TestResolveSize(t *testing.T) {
	cases := []struct {
		name       string
		size       string
		resolution string
		ratio      string
		defaultRat string
		want       string
		wantErr    bool
	}{
		{"no options", "", "", "", "1:1", "", false},
		{"1K 16:9", "", "1K", "16:9", "1:1", "1536x864", false},
		{"2K 16:9", "", "2K", "16:9", "1:1", "2048x1152", false},
		{"4K 16:9", "", "4K", "16:9", "1:1", "3840x2160", false},
		{"9:16 2K", "", "2k", "9:16", "1:1", "1152x2048", false},
		{"1:1 4K", "", "4K", "1:1", "1:1", "2880x2880", false},
		{"4:3 2K", "", "2K", "4:3", "1:1", "2048x1536", false},
		{"3:4 4K", "", "4K", "3:4", "1:1", "2480x3312", false},
		{"only ratio defaults 1K", "", "", "16:9", "1:1", "1536x864", false},
		{"only resolution uses default ratio", "", "2K", "", "1:1", "2048x2048", false},
		{"only resolution uses detected ratio", "", "2K", "", "16:9", "2048x1152", false},
		{"ratio separators normalized", "", "2K", " 16 x 9 ", "1:1", "2048x1152", false},
		{"fullwidth colon", "", "1K", "4：3", "1:1", "1024x768", false},
		{"raw size auto", "auto", "", "", "1:1", "auto", false},
		{"raw size pixels", "2048x1152", "", "", "1:1", "2048x1152", false},
		{"raw size tier", "2K", "", "", "1:1", "2K", false},
		{"raw size conflicts resolution", "1024x1024", "2K", "", "1:1", "", true},
		{"raw size conflicts ratio", "1024x1024", "", "16:9", "1:1", "", true},
		{"invalid resolution", "", "8K", "16:9", "1:1", "", true},
		{"invalid ratio", "", "2K", "7:5", "1:1", "", true},
		{"resolution only without default ratio", "", "2K", "", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveSize(tc.size, tc.resolution, tc.ratio, tc.defaultRat)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("期望错误，得到 %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外错误: %v", err)
			}
			if got != tc.want {
				t.Fatalf("resolveSize() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPresetSizesValid(t *testing.T) {
	if len(sizePresets) != 15 {
		t.Fatalf("预设比例数量 = %d, want 15", len(sizePresets))
	}
	for _, p := range sizePresets {
		for _, res := range []string{"1K", "2K", "4K"} {
			dims, ok := p.sizes[res]
			if !ok {
				t.Fatalf("%s 缺少 %s", p.ratio, res)
			}
			w, h := dims[0], dims[1]
			if w%16 != 0 || h%16 != 0 {
				t.Errorf("%s %s = %dx%d 两边必须是 16 的倍数", p.ratio, res, w, h)
			}
			longSide, shortSide := w, h
			if longSide < shortSide {
				longSide, shortSide = shortSide, longSide
			}
			if longSide > 3840 {
				t.Errorf("%s %s = %dx%d 最长边超过 3840", p.ratio, res, w, h)
			}
			if longSide > shortSide*3 {
				t.Errorf("%s %s = %dx%d 长宽比超过 3:1", p.ratio, res, w, h)
			}
			pixels := w * h
			if pixels < 655360 || pixels > 8294400 {
				t.Errorf("%s %s = %dx%d 像素数 %d 超出范围", p.ratio, res, w, h, pixels)
			}
			parts := strings.Split(p.ratio, ":")
			rw, _ := strconv.Atoi(parts[0])
			rh, _ := strconv.Atoi(parts[1])
			if rw > rh && w < h {
				t.Errorf("%s %s = %dx%d 方向错误", p.ratio, res, w, h)
			}
			if rw < rh && w > h {
				t.Errorf("%s %s = %dx%d 方向错误", p.ratio, res, w, h)
			}
			if rw == rh && w != h {
				t.Errorf("%s %s = %dx%d 应为正方形", p.ratio, res, w, h)
			}
		}
	}
}

func TestNearestRatio(t *testing.T) {
	cases := []struct {
		w, h int
		want string
	}{
		{160, 90, "16:9"},
		{1920, 1080, "16:9"},
		{1080, 1920, "9:16"},
		{1024, 1024, "1:1"},
		{1200, 900, "4:3"},
		{900, 1200, "3:4"},
		{200, 100, "2:1"},
		{100, 200, "1:2"},
		{300, 100, "3:1"},
		{1500, 1000, "3:2"},
	}
	for _, tc := range cases {
		if got := nearestRatio(tc.w, tc.h); got != tc.want {
			t.Errorf("nearestRatio(%d,%d) = %q, want %q", tc.w, tc.h, got, tc.want)
		}
	}
}

func TestDetectInputRatio(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wide.png")
	if err := os.WriteFile(path, makeTestPNG(t, 160, 90, color.RGBA{255, 0, 0, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	ratio, ok := detectInputRatio(path)
	if !ok || ratio != "16:9" {
		t.Fatalf("detectInputRatio = %q, %v; want 16:9, true", ratio, ok)
	}
	if _, ok := detectInputRatio(filepath.Join(dir, "missing.png")); ok {
		t.Fatal("缺失文件不应识别出比例")
	}
}

func TestPlanOutputPaths(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	base := "image-20261222-120000"
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, base+".png"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		output  string
		count   int
		want    []string
		wantErr bool
	}{
		{"default single", "", 1, []string{base + ".png"}, false},
		{"default multi", "", 3, []string{base + "-1.png", base + "-2.png", base + "-3.png"}, false},
		{"explicit png single", "out.png", 1, []string{"out.png"}, false},
		{"explicit no ext", "out", 1, []string{"out.png"}, false},
		{"explicit subdir", filepath.Join("sub", "out.png"), 1, []string{filepath.Join("sub", "out.png")}, false},
		{"explicit multi", "out.png", 2, []string{"out-1.png", "out-2.png"}, false},
		{"trailing slash dir", "posters" + string(os.PathSeparator), 2, []string{filepath.Join("posters", base+"-1.png"), filepath.Join("posters", base+"-2.png")}, false},
		{"bad ext", "out.jpg", 1, nil, true},
		{"zero count", "out.png", 0, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := planOutputPaths(tc.output, tc.count, now)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("期望错误，得到 %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外错误: %v", err)
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("planOutputPaths = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("existing default name gets suffix", func(t *testing.T) {
		got, err := planOutputPaths(tempDir+string(os.PathSeparator), 1, now)
		if err != nil {
			t.Fatal(err)
		}
		if got[0] != filepath.Join(tempDir, base+"-2.png") {
			t.Fatalf("got %v, want suffix -2", got)
		}
	})
}

func TestPreparePNG(t *testing.T) {
	raw := makeTestPNG(t, 8, 6, color.RGBA{10, 20, 30, 255})
	t.Run("png passthrough", func(t *testing.T) {
		img, err := preparePNG(b64(raw))
		if err != nil {
			t.Fatal(err)
		}
		if img.width != 8 || img.height != 6 || img.converted {
			t.Fatalf("got %dx%d converted=%v", img.width, img.height, img.converted)
		}
		if !bytes.Equal(img.data, raw) {
			t.Fatal("PNG 应原样保存")
		}
	})
	t.Run("data url and whitespace", func(t *testing.T) {
		encoded := b64(raw)
		value := "data:image/png;base64," + encoded[:10] + "\n" + encoded[10:] + "  "
		img, err := preparePNG(value)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(img.data, raw) {
			t.Fatal("解码结果不一致")
		}
	})
	t.Run("unpadded base64", func(t *testing.T) {
		value := strings.TrimRight(b64(raw), "=")
		img, err := preparePNG(value)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(img.data, raw) {
			t.Fatal("无填充 base64 解码结果不一致")
		}
	})
	t.Run("jpeg converted to png", func(t *testing.T) {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 10, 5)), nil); err != nil {
			t.Fatal(err)
		}
		img, err := preparePNG(b64(buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if !img.converted || img.width != 10 || img.height != 5 {
			t.Fatalf("got converted=%v %dx%d", img.converted, img.width, img.height)
		}
		if !bytes.HasPrefix(img.data, pngSignature) {
			t.Fatal("转换结果不是 PNG")
		}
	})
	invalid := []struct {
		name   string
		value  string
		wantIn string
	}{
		{"empty", "", "为空"},
		{"bad base64", "!!!notbase64!!!", "base64"},
		{"not an image", b64([]byte("hello world")), "无法识别"},
		{"webp", b64([]byte("RIFF\x20\x00\x00\x00WEBPVP8 ")), "WebP"},
		{"truncated png", b64(pngSignature), "PNG 数据无效"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := preparePNG(tc.value)
			if err == nil || !strings.Contains(err.Error(), tc.wantIn) {
				t.Fatalf("err = %v, want contains %q", err, tc.wantIn)
			}
		})
	}
}

func TestSplitArgs(t *testing.T) {
	valueFlags := map[string]bool{"resolution": true, "o": true, "n": true, "prompt": true}
	cases := []struct {
		name      string
		args      []string
		wantFlags []string
		wantPos   []string
	}{
		{"flags after prompt", []string{"hello", "--resolution", "2K", "-o=out.png", "-n", "2"}, []string{"--resolution", "2K", "-o=out.png", "-n", "2"}, []string{"hello"}},
		{"flags before prompt", []string{"--resolution", "2K", "hello"}, []string{"--resolution", "2K"}, []string{"hello"}},
		{"double dash", []string{"--", "-starts-with-dash", "x"}, nil, []string{"-starts-with-dash", "x"}},
		{"flag value starting with dash", []string{"--prompt", "-negative"}, []string{"--prompt", "-negative"}, nil},
		{"help is boolean", []string{"hello", "--help"}, []string{"--help"}, []string{"hello"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flags, pos := splitArgs(tc.args, valueFlags)
			if strings.Join(flags, "|") != strings.Join(tc.wantFlags, "|") || strings.Join(pos, "|") != strings.Join(tc.wantPos, "|") {
				t.Fatalf("splitArgs = %v, %v; want %v, %v", flags, pos, tc.wantFlags, tc.wantPos)
			}
		})
	}
}

func TestResolvePrompt(t *testing.T) {
	if p, err := resolvePrompt("", []string{"hello"}); err != nil || p != "hello" {
		t.Fatalf("got %q, %v", p, err)
	}
	if p, err := resolvePrompt("hello", nil); err != nil || p != "hello" {
		t.Fatalf("got %q, %v", p, err)
	}
	if _, err := resolvePrompt("", nil); err == nil {
		t.Fatal("空提示词应报错")
	}
	if _, err := resolvePrompt("a", []string{"b"}); err == nil {
		t.Fatal("重复提示词应报错")
	}
	if _, err := resolvePrompt("", []string{"a", "b"}); err == nil {
		t.Fatal("多个位置参数应报错")
	}
}
