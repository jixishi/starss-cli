package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestGlobalHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"-h"}, {"--help"}, {"help"}} {
		res := runCli(t, "", args, map[string]string{"STARSS_BASE_URL": "http://127.0.0.1:1/v1"})
		if res.exitCode != 0 {
			t.Fatalf("args %v exit=%d stderr=%s", args, res.exitCode, res.stderr)
		}
		for _, want := range []string{"Starss API CLI", "image", "edit", "video", "upscale", "MiniMax-H3", "auto-hd", "cf", "Cloudflare", "-skill", "STARSS_API_KEY", "openai-upscale/gpt-image-2.6", "16:9", "b64_json", "动态获取失败"} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("全局帮助应包含 %q", want)
			}
		}
	}
}

func TestSubcommandHelp(t *testing.T) {
	imageRes := runCli(t, "", []string{"image", "--help"}, nil)
	if imageRes.exitCode != 0 {
		t.Fatalf("image --help exit=%d stderr=%s", imageRes.exitCode, imageRes.stderr)
	}
	for _, want := range []string{"用法: starss-cli image", "-prompt", "-resolution", "-ratio", "-size", "-output", "-model", "-quality", "-api-key", "-base-url", "-timeout", "-n", "16:9"} {
		if !strings.Contains(imageRes.stdout, want) {
			t.Errorf("image --help 应包含 %q", want)
		}
	}
	for _, notWant := range []string{"\n  -mask", "\n  -image"} {
		if strings.Contains(imageRes.stdout, notWant) {
			t.Errorf("image --help 不应包含编辑专属参数 %q", notWant)
		}
	}
	editRes := runCli(t, "", []string{"edit", "--help"}, nil)
	if editRes.exitCode != 0 {
		t.Fatalf("edit --help exit=%d stderr=%s", editRes.exitCode, editRes.stderr)
	}
	for _, want := range []string{"用法: starss-cli edit", "-image", "-mask", "-prompt", "-resolution", "-ratio", "-size", "-output", "-model", "-quality", "-timeout"} {
		if !strings.Contains(editRes.stdout, want) {
			t.Errorf("edit --help 应包含 %q", want)
		}
	}
}

func TestSkillOutput(t *testing.T) {
	var first string
	for _, arg := range []string{"-skill", "--skill", "skill"} {
		res := runCli(t, "", []string{arg}, nil)
		if res.exitCode != 0 {
			t.Fatalf("%s exit=%d stderr=%s", arg, res.exitCode, res.stderr)
		}
		for _, want := range []string{
			"name: starss-cli",
			"POST /v1/images/generations",
			"POST /v1/images/edits",
			"POST /v1/videos",
			"starss-cli image",
			"starss-cli edit",
			"starss-cli video",
			"starss-cli upscale",
			"MiniMax-H3",
			"minimax-h3-1440p",
			"auto-hd",
			"starss-cli cf",
			"Cloudflare 优选 IP 写入 hosts",
			"starss-cli cf-best",
			"STARSS_API_KEY",
			"openai-upscale/gpt-image-2.6",
			"| 16:9 | 1536x864 | 2048x1152 | 3840x2160 |",
			"| 9:16 | 864x1536 | 1152x2048 | 2160x3840 |",
			"| 21:9 |",
			"b64_json",
			"✅ 已保存:",
		} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("%s 输出应包含 %q", arg, want)
			}
		}
		if first == "" {
			first = res.stdout
		} else if res.stdout != first {
			t.Errorf("%s 输出与 -skill 不一致", arg)
		}
	}
	if !strings.HasPrefix(first, "---\nname: starss-cli\n") {
		t.Errorf("skill 应以 YAML frontmatter 开头")
	}
}

func TestGenerateEndToEnd(t *testing.T) {
	t.Run("2K 16:9 n=2 explicit output", func(t *testing.T) {
		img1 := makeTestPNG(t, 80, 45, color.RGBA{255, 0, 0, 255})
		img2 := makeTestPNG(t, 64, 36, color.RGBA{0, 0, 255, 255})
		var gotPath, gotAuth, gotCT, gotUA string
		var gotBody generationRequest
		var decodeErr error
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			gotCT = r.Header.Get("Content-Type")
			gotUA = r.Header.Get("User-Agent")
			raw, _ := io.ReadAll(r.Body)
			decodeErr = json.Unmarshal(raw, &gotBody)
			respondImageData(w,
				map[string]string{"b64_json": b64(img1), "revised_prompt": "优化后的提示词一"},
				map[string]string{"b64_json": b64(img2), "revised_prompt": "优化后的提示词二"},
			)
		})
		dir := t.TempDir()
		res := runCli(t, dir, []string{"image", "a red circle", "--resolution", "2k", "--ratio", "16:9", "-n", "2", "-o", "out.png", "--quality", "high"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL})
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if decodeErr != nil {
			t.Fatalf("请求 JSON 解析失败: %v", decodeErr)
		}
		if gotPath != "/v1/images/generations" {
			t.Errorf("path = %q", gotPath)
		}
		if gotAuth != "Bearer sk-test" {
			t.Errorf("Authorization = %q", gotAuth)
		}
		if !strings.HasPrefix(gotCT, "application/json") {
			t.Errorf("Content-Type = %q", gotCT)
		}
		if gotUA != "starss-cli/1.0" {
			t.Errorf("User-Agent = %q", gotUA)
		}
		if gotBody.Model != defaultModel || gotBody.Prompt != "a red circle" || gotBody.N != 2 || gotBody.Size != "2048x1152" || gotBody.Quality != "high" || gotBody.ResponseFormat != "b64_json" {
			t.Errorf("请求体不符: %+v", gotBody)
		}
		want1 := filepath.Join(dir, "out-1.png")
		want2 := filepath.Join(dir, "out-2.png")
		paths := savedPaths(res.stdout)
		if len(paths) != 2 || paths[0] != want1 || paths[1] != want2 {
			t.Fatalf("saved paths = %v, want [%s %s]\nstdout: %s", paths, want1, want2, res.stdout)
		}
		for _, want := range []string{"优化后的提示词一", "优化后的提示词二"} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("stdout 应包含 %q", want)
			}
		}
		data1, err := os.ReadFile(want1)
		if err != nil || !bytes.Equal(data1, img1) {
			t.Fatalf("out-1.png 内容不符 err=%v", err)
		}
		data2, err := os.ReadFile(want2)
		if err != nil || !bytes.Equal(data2, img2) {
			t.Fatalf("out-2.png 内容不符 err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "out.png")); !os.IsNotExist(err) {
			t.Errorf("n>1 时不应写入 out.png")
		}
	})

	t.Run("defaults and default output name", func(t *testing.T) {
		img := makeTestPNG(t, 32, 32, color.RGBA{1, 2, 3, 255})
		var got generationRequest
		var gotAuth, gotPath string
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.URL.Path
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &got)
			respondSinglePNG(w, img, "")
		})
		dir := t.TempDir()
		res := runCli(t, dir, []string{"image", "hello"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL + "/v1"})
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if gotPath != "/v1/images/generations" || gotAuth != "Bearer sk-test" {
			t.Errorf("path=%q auth=%q", gotPath, gotAuth)
		}
		if got.Model != defaultModel || got.Prompt != "hello" || got.N != 1 || got.Size != "" || got.Quality != "" || got.ResponseFormat != "b64_json" {
			t.Errorf("默认请求不符: %+v", got)
		}
		paths := savedPaths(res.stdout)
		if len(paths) != 1 || !filepath.IsAbs(paths[0]) {
			t.Fatalf("saved paths = %v", paths)
		}
		if !regexp.MustCompile(`^image-\d{8}-\d{6}\.png$`).MatchString(filepath.Base(paths[0])) {
			t.Errorf("默认文件名不符: %s", paths[0])
		}
		if filepath.Dir(paths[0]) != dir {
			t.Errorf("默认输出目录 = %q, want %q", filepath.Dir(paths[0]), dir)
		}
		data, err := os.ReadFile(paths[0])
		if err != nil || !bytes.Equal(data, img) {
			t.Fatalf("默认输出内容不符 err=%v", err)
		}
	})

	t.Run("env fallbacks and flag prompt", func(t *testing.T) {
		img := makeTestPNG(t, 20, 10, color.RGBA{9, 9, 9, 255})
		var got generationRequest
		var gotAuth, gotPath string
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.URL.Path
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &got)
			respondSinglePNG(w, img, "")
		})
		dir := t.TempDir()
		res := runCli(t, dir, []string{"image", "--prompt", "flag prompt", "--ratio", "4:3", "-o", "flag.png"}, map[string]string{"NEWAPI_API_KEY": "sk-newapi", "STARSS_IMAGE_MODEL": "gemini/nano-banana-3", "STARSS_BASE_URL": srv.URL + "/v1/"})
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if gotPath != "/v1/images/generations" || gotAuth != "Bearer sk-newapi" {
			t.Errorf("path=%q auth=%q", gotPath, gotAuth)
		}
		if got.Model != "gemini/nano-banana-3" || got.Prompt != "flag prompt" || got.Size != "1024x768" || got.N != 1 {
			t.Errorf("请求不符: %+v", got)
		}
		if data, err := os.ReadFile(filepath.Join(dir, "flag.png")); err != nil || !bytes.Equal(data, img) {
			t.Fatalf("flag.png 内容不符 err=%v", err)
		}
	})

	t.Run("api key model size and base url flags", func(t *testing.T) {
		img := makeTestPNG(t, 20, 10, color.RGBA{4, 5, 6, 255})
		var got generationRequest
		var gotAuth, gotPath string
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.URL.Path
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &got)
			respondSinglePNG(w, img, "")
		})
		dir := t.TempDir()
		res := runCli(t, dir, []string{"image", "raw", "--api-key", "sk-flag", "--model", "gemini/nano-banana-pro", "--size", "auto", "--base-url", srv.URL + "/v1/"}, map[string]string{"STARSS_BASE_URL": "http://127.0.0.1:1"})
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if gotPath != "/v1/images/generations" || gotAuth != "Bearer sk-flag" {
			t.Errorf("path=%q auth=%q", gotPath, gotAuth)
		}
		if got.Model != "gemini/nano-banana-pro" || got.Size != "auto" || got.ResponseFormat != "b64_json" {
			t.Errorf("请求不符: %+v", got)
		}
		paths := savedPaths(res.stdout)
		if len(paths) != 1 {
			t.Fatalf("saved paths = %v", paths)
		}
		if data, err := os.ReadFile(paths[0]); err != nil || !bytes.Equal(data, img) {
			t.Fatalf("输出内容不符 err=%v", err)
		}
	})
}

type recordedPart struct {
	Field       string
	Filename    string
	ContentType string
	Data        []byte
}

type editCapture struct {
	Path        string
	Auth        string
	ContentType string
	ParseError  string
	Fields      map[string][]string
	Parts       []recordedPart
}

func captureEditRequest(r *http.Request) *editCapture {
	c := &editCapture{
		Path:        r.URL.Path,
		Auth:        r.Header.Get("Authorization"),
		ContentType: r.Header.Get("Content-Type"),
		Fields:      map[string][]string{},
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		c.ParseError = err.Error()
		return c
	}
	for k, vals := range r.MultipartForm.Value {
		c.Fields[k] = append([]string(nil), vals...)
	}
	for field, headers := range r.MultipartForm.File {
		for _, fh := range headers {
			f, err := fh.Open()
			if err != nil {
				c.ParseError = err.Error()
				continue
			}
			data, err := io.ReadAll(f)
			_ = f.Close()
			if err != nil {
				c.ParseError = err.Error()
				continue
			}
			c.Parts = append(c.Parts, recordedPart{Field: field, Filename: fh.Filename, ContentType: fh.Header.Get("Content-Type"), Data: data})
		}
	}
	return c
}

func (c *editCapture) field(name string) (string, bool) {
	vals, ok := c.Fields[name]
	if !ok || len(vals) == 0 {
		return "", false
	}
	return vals[0], true
}

func (c *editCapture) partsFor(field string) []recordedPart {
	var out []recordedPart
	for _, p := range c.Parts {
		if p.Field == field {
			out = append(out, p)
		}
	}
	return out
}

func TestEditEndToEnd(t *testing.T) {
	envFor := func(base string) map[string]string {
		return map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": base}
	}

	t.Run("single image with mask and size", func(t *testing.T) {
		input := makeTestPNG(t, 80, 45, color.RGBA{255, 0, 0, 255})
		mask := makeTestPNG(t, 80, 45, color.RGBA{0, 0, 0, 0})
		out := makeTestPNG(t, 64, 36, color.RGBA{0, 0, 255, 255})
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "input.png"), input, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "mask.png"), mask, 0o644); err != nil {
			t.Fatal(err)
		}
		var cap *editCapture
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			cap = captureEditRequest(r)
			if cap.ParseError != "" {
				http.Error(w, cap.ParseError, http.StatusBadRequest)
				return
			}
			respondSinglePNG(w, out, "")
		})
		res := runCli(t, dir, []string{"edit", "make it blue", "--image", "input.png", "--mask", "mask.png", "--resolution", "1K", "--ratio", "1:1", "-o", "edited.png"}, envFor(srv.URL))
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if cap == nil || cap.ParseError != "" {
			t.Fatalf("multipart 解析失败: %+v", cap)
		}
		if cap.Path != "/v1/images/edits" || cap.Auth != "Bearer sk-test" {
			t.Errorf("path=%q auth=%q", cap.Path, cap.Auth)
		}
		if !strings.HasPrefix(cap.ContentType, "multipart/form-data; boundary=") {
			t.Errorf("Content-Type = %q", cap.ContentType)
		}
		wantFields := map[string]string{"model": defaultModel, "prompt": "make it blue", "n": "1", "size": "1024x1024", "response_format": "b64_json"}
		for k, want := range wantFields {
			if got, ok := cap.field(k); !ok || got != want {
				t.Errorf("field %s = %q, %v; want %q", k, got, ok, want)
			}
		}
		if _, ok := cap.field("quality"); ok {
			t.Errorf("未指定 quality 时不应发送该字段")
		}
		imgs := cap.partsFor("image")
		if len(imgs) != 1 || imgs[0].Filename != "input.png" || imgs[0].ContentType != "image/png" || !bytes.Equal(imgs[0].Data, input) {
			t.Errorf("image part 不符: %+v", imgs)
		}
		masks := cap.partsFor("mask")
		if len(masks) != 1 || masks[0].Filename != "mask.png" || masks[0].ContentType != "image/png" || !bytes.Equal(masks[0].Data, mask) {
			t.Errorf("mask part 不符: %+v", masks)
		}
		if len(cap.partsFor("image[]")) != 0 {
			t.Errorf("单图不应使用 image[] 字段")
		}
		wantPath := filepath.Join(dir, "edited.png")
		paths := savedPaths(res.stdout)
		if len(paths) != 1 || paths[0] != wantPath {
			t.Fatalf("saved paths = %v, want [%s]", paths, wantPath)
		}
		if data, err := os.ReadFile(wantPath); err != nil || !bytes.Equal(data, out) {
			t.Fatalf("edited.png 内容不符 err=%v", err)
		}
	})

	t.Run("multiple images detected ratio and n=2", func(t *testing.T) {
		a := makeTestPNG(t, 160, 90, color.RGBA{255, 0, 0, 255})
		b := makeTestPNG(t, 100, 100, color.RGBA{0, 255, 0, 255})
		out1 := makeTestPNG(t, 48, 27, color.RGBA{0, 0, 255, 255})
		out2 := makeTestPNG(t, 32, 32, color.RGBA{255, 255, 0, 255})
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.png"), a, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "b.png"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		var cap *editCapture
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			cap = captureEditRequest(r)
			if cap.ParseError != "" {
				http.Error(w, cap.ParseError, http.StatusBadRequest)
				return
			}
			respondImageData(w, map[string]string{"b64_json": b64(out1)}, map[string]string{"b64_json": b64(out2)})
		})
		res := runCli(t, dir, []string{"edit", "combine", "-i", "a.png", "--image", "b.png", "--resolution", "2K", "-n", "2", "--quality", "medium", "-o", "multi.png"}, envFor(srv.URL))
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if cap == nil || cap.ParseError != "" {
			t.Fatalf("multipart 解析失败: %+v", cap)
		}
		wantFields := map[string]string{"model": defaultModel, "prompt": "combine", "n": "2", "size": "2048x1152", "quality": "medium", "response_format": "b64_json"}
		for k, want := range wantFields {
			if got, ok := cap.field(k); !ok || got != want {
				t.Errorf("field %s = %q, %v; want %q", k, got, ok, want)
			}
		}
		imgs := cap.partsFor("image[]")
		if len(imgs) != 2 {
			t.Fatalf("image[] parts = %d, want 2", len(imgs))
		}
		if imgs[0].Filename != "a.png" || imgs[1].Filename != "b.png" || !bytes.Equal(imgs[0].Data, a) || !bytes.Equal(imgs[1].Data, b) {
			t.Errorf("多图 parts 不符: %+v", imgs)
		}
		if len(cap.partsFor("image")) != 0 {
			t.Errorf("多图不应使用单数 image 字段")
		}
		want1 := filepath.Join(dir, "multi-1.png")
		want2 := filepath.Join(dir, "multi-2.png")
		paths := savedPaths(res.stdout)
		if len(paths) != 2 || paths[0] != want1 || paths[1] != want2 {
			t.Fatalf("saved paths = %v, want [%s %s]", paths, want1, want2)
		}
		if data, err := os.ReadFile(want1); err != nil || !bytes.Equal(data, out1) {
			t.Fatalf("multi-1.png 内容不符 err=%v", err)
		}
		if data, err := os.ReadFile(want2); err != nil || !bytes.Equal(data, out2) {
			t.Fatalf("multi-2.png 内容不符 err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "multi.png")); !os.IsNotExist(err) {
			t.Errorf("n>1 时不应写入 multi.png")
		}
	})

	t.Run("no size flags omits size and only ratio defaults to 1K", func(t *testing.T) {
		a := makeTestPNG(t, 160, 90, color.RGBA{255, 0, 0, 255})
		out := makeTestPNG(t, 24, 24, color.RGBA{0, 255, 0, 255})
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.png"), a, 0o644); err != nil {
			t.Fatal(err)
		}
		var cap *editCapture
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			cap = captureEditRequest(r)
			if cap.ParseError != "" {
				http.Error(w, cap.ParseError, http.StatusBadRequest)
				return
			}
			respondSinglePNG(w, out, "")
		})
		res := runCli(t, dir, []string{"edit", "plain", "--image", "a.png", "-o", "plain.png"}, envFor(srv.URL))
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if _, ok := cap.field("size"); ok {
			t.Errorf("未指定尺寸时不应发送 size 字段")
		}
		if got, _ := cap.field("n"); got != "1" {
			t.Errorf("n = %q, want 1", got)
		}
		if got, _ := cap.field("response_format"); got != "b64_json" {
			t.Errorf("response_format = %q", got)
		}
		if data, err := os.ReadFile(filepath.Join(dir, "plain.png")); err != nil || !bytes.Equal(data, out) {
			t.Fatalf("plain.png 内容不符 err=%v", err)
		}

		cap = nil
		res = runCli(t, dir, []string{"edit", "portrait", "--image", "a.png", "--ratio", "9:16", "-o", "portrait.png"}, envFor(srv.URL))
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if got, ok := cap.field("size"); !ok || got != "864x1536" {
			t.Errorf("size = %q, %v; want 864x1536", got, ok)
		}
	})

	t.Run("only resolution with unreadable input ratio fails before request", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "bad.png"), []byte("not an image"), 0o644); err != nil {
			t.Fatal(err)
		}
		hit := false
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			hit = true
			respondSinglePNG(w, makeTestPNG(t, 8, 8, color.White), "")
		})
		res := runCli(t, dir, []string{"edit", "x", "--image", "bad.png", "--resolution", "2K", "-o", "out.png"}, envFor(srv.URL))
		if res.exitCode != 1 || !strings.Contains(res.stderr, "无法确定画面比例") {
			t.Fatalf("exit=%d stderr=%s", res.exitCode, res.stderr)
		}
		if hit {
			t.Errorf("比例无法确定时不应发起 API 请求")
		}
		if _, err := os.Stat(filepath.Join(dir, "out.png")); !os.IsNotExist(err) {
			t.Errorf("失败时不应生成输出文件")
		}
	})

	t.Run("missing input image", func(t *testing.T) {
		dir := t.TempDir()
		res := runCli(t, dir, []string{"edit", "x", "--image", "missing.png", "-o", "out.png"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": "http://127.0.0.1:1"})
		if res.exitCode != 1 || !strings.Contains(res.stderr, "读取图片失败") || !strings.Contains(res.stderr, "missing.png") {
			t.Fatalf("exit=%d stderr=%s", res.exitCode, res.stderr)
		}
	})
}

func TestAliases(t *testing.T) {
	img := makeTestPNG(t, 16, 16, color.RGBA{7, 8, 9, 255})
	for _, alias := range []string{"img", "gen", "generate"} {
		t.Run(alias, func(t *testing.T) {
			var gotPath string
			srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				respondSinglePNG(w, img, "")
			})
			dir := t.TempDir()
			res := runCli(t, dir, []string{alias, "alias test", "-o", "out.png"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL})
			if res.exitCode != 0 {
				t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
			}
			if gotPath != "/v1/images/generations" {
				t.Errorf("path = %q", gotPath)
			}
			if _, err := os.Stat(filepath.Join(dir, "out.png")); err != nil {
				t.Errorf("输出文件不存在: %v", err)
			}
		})
	}
	t.Run("edits", func(t *testing.T) {
		input := makeTestPNG(t, 16, 16, color.RGBA{1, 1, 1, 255})
		out := makeTestPNG(t, 16, 16, color.RGBA{2, 2, 2, 255})
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.png"), input, 0o644); err != nil {
			t.Fatal(err)
		}
		var gotPath string
		srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			cap := captureEditRequest(r)
			if cap.ParseError != "" {
				http.Error(w, cap.ParseError, http.StatusBadRequest)
				return
			}
			respondSinglePNG(w, out, "")
		})
		res := runCli(t, dir, []string{"edits", "alias edit", "--image", "a.png", "-o", "out.png"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL})
		if res.exitCode != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
		}
		if gotPath != "/v1/images/edits" {
			t.Errorf("path = %q", gotPath)
		}
		if _, err := os.Stat(filepath.Join(dir, "out.png")); err != nil {
			t.Errorf("输出文件不存在: %v", err)
		}
	})
}

func TestHeartbeatPaddedImageResponse(t *testing.T) {
	img := makeTestPNG(t, 24, 16, color.RGBA{20, 30, 40, 255})
	body := "   \n\t  " + fmt.Sprintf(`{"created":1,"data":[{"b64_json":%q}]}`, b64(img))
	srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, " ")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, body[2:])
	})
	dir := t.TempDir()
	res := runCli(t, dir, []string{"image", "heartbeat", "-o", "heartbeat.png", "--timeout", "10s"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
	}
	data, err := os.ReadFile(filepath.Join(dir, "heartbeat.png"))
	if err != nil || !bytes.Equal(data, img) {
		t.Fatalf("heartbeat.png 内容不符 err=%v", err)
	}
}

func TestAPIErrorResponses(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr []string
	}{
		{"401 json", 401, `{"error":{"message":"Invalid token","type":"new_api_error"}}`, []string{"HTTP 401", "Invalid token"}},
		{"429 json", 429, `{"error":{"message":"Rate limit exceeded"}}`, []string{"HTTP 429", "Rate limit exceeded"}},
		{"502 html", 502, `<html>Bad Gateway</html>`, []string{"HTTP 502", "Bad Gateway"}},
		{"200 invalid json", 200, `not json`, []string{"无效的 JSON"}},
		{"200 empty data", 200, `{"created":1,"data":[]}`, []string{"空结果"}},
		{"200 url only", 200, `{"created":1,"data":[{"url":"https://example.com/a.png"}]}`, []string{"b64_json"}},
		{"200 bad base64", 200, `{"created":1,"data":[{"b64_json":"!!!notbase64!!!"}]}`, []string{"base64"}},
		{"200 non image", 200, fmt.Sprintf(`{"created":1,"data":[{"b64_json":%q}]}`, b64([]byte("hello world"))), []string{"无法识别"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			dir := t.TempDir()
			res := runCli(t, dir, []string{"image", "x", "-o", "out.png"}, map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": srv.URL})
			if res.exitCode != 1 {
				t.Fatalf("exit=%d, want 1; stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(res.stderr, want) {
					t.Errorf("stderr 应包含 %q, 得到: %s", want, res.stderr)
				}
			}
			if strings.Contains(res.stdout, "已保存") {
				t.Errorf("失败时 stdout 不应出现已保存: %s", res.stdout)
			}
			if _, err := os.Stat(filepath.Join(dir, "out.png")); !os.IsNotExist(err) {
				t.Errorf("失败时不应生成输出文件")
			}
		})
	}
}

func TestValidationErrors(t *testing.T) {
	keyEnv := map[string]string{"STARSS_API_KEY": "sk-test", "STARSS_BASE_URL": "http://127.0.0.1:1"}
	cases := []struct {
		name       string
		args       []string
		env        map[string]string
		wantStderr []string
	}{
		{"invalid resolution", []string{"image", "x", "--resolution", "8K"}, keyEnv, []string{"8K", "1K", "2K", "4K"}},
		{"invalid ratio", []string{"image", "x", "--ratio", "7:5"}, keyEnv, []string{"7:5", "16:9"}},
		{"size conflict", []string{"image", "x", "--size", "1024x1024", "--ratio", "16:9"}, keyEnv, []string{"--size", "--ratio"}},
		{"count zero", []string{"image", "x", "-n", "0"}, keyEnv, []string{"1 到 10"}},
		{"count too high", []string{"edit", "x", "--image", "a.png", "-n", "11"}, keyEnv, []string{"1 到 10"}},
		{"bad output ext", []string{"image", "x", "-o", "out.jpg"}, keyEnv, []string{".png"}},
		{"double prompt", []string{"image", "hello", "--prompt", "world"}, keyEnv, []string{"提示词只能提供一次"}},
		{"two positional prompts", []string{"image", "a", "b"}, keyEnv, []string{"只接受一个位置参数"}},
		{"missing edit image", []string{"edit", "x"}, keyEnv, []string{"--image"}},
		{"unknown command", []string{"foo"}, nil, []string{"未知命令"}},
		{"image missing prompt", []string{"image"}, keyEnv, []string{"请提供图像描述"}},
		{"edit missing prompt", []string{"edit", "--image", "a.png"}, keyEnv, []string{"请提供图像描述"}},
		{"missing api key", []string{"image", "x"}, nil, []string{"STARSS_API_KEY 未设置"}},
		{"zero timeout", []string{"image", "x", "--timeout", "0s"}, keyEnv, []string{"--timeout"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			res := runCli(t, dir, tc.args, tc.env)
			if res.exitCode != 1 {
				t.Fatalf("exit=%d, want 1; stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
			}
			for _, want := range tc.wantStderr {
				if !strings.Contains(res.stderr, want) {
					t.Errorf("stderr 应包含 %q, 得到: %s", want, res.stderr)
				}
			}
		})
	}
}

func liveKey(t *testing.T) string {
	t.Helper()
	key := strings.TrimSpace(os.Getenv("STARSS_API_KEY"))
	if os.Getenv("STARSS_LIVE_TEST") != "1" || key == "" {
		t.Skip("需要 STARSS_LIVE_TEST=1 和 STARSS_API_KEY 才运行真实网关测试（会产生 API 费用）")
	}
	return key
}

func TestLiveGenerate(t *testing.T) {
	key := liveKey(t)
	dir := t.TempDir()
	res := runCli(t, dir, []string{"image", "A simple flat red circle centered on a pure white background, minimal test image", "--resolution", "1K", "--ratio", "1:1", "-o", "live-generate.png"}, map[string]string{"STARSS_API_KEY": key})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
	}
	data, err := os.ReadFile(filepath.Join(dir, "live-generate.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, pngSignature) {
		t.Fatal("输出不是 PNG")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("PNG 解码失败: %v", err)
	}
	t.Logf("生成成功: %dx%d, stdout: %s", cfg.Width, cfg.Height, res.stdout)
}

func TestLiveEdit(t *testing.T) {
	key := liveKey(t)
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "input.png")
	if err := os.WriteFile(inputPath, makeTestPNG(t, 1024, 1024, color.RGBA{255, 0, 0, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	res := runCli(t, dir, []string{"edit", "Change the red square to blue, keep everything else the same", "--image", inputPath, "--resolution", "1K", "--ratio", "1:1", "-o", "live-edit.png"}, map[string]string{"STARSS_API_KEY": key})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
	}
	data, err := os.ReadFile(filepath.Join(dir, "live-edit.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, pngSignature) {
		t.Fatal("输出不是 PNG")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("PNG 解码失败: %v", err)
	}
	t.Logf("编辑成功: %dx%d, stdout: %s", cfg.Width, cfg.Height, res.stdout)
}
