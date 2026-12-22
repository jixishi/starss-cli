package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPricingURLFor(t *testing.T) {
	cases := map[string]string{
		"https://example.com/v1":        "https://example.com/api/pricing",
		"https://example.com/v1/":       "https://example.com/api/pricing",
		"https://example.com":           "https://example.com/api/pricing",
		"http://127.0.0.1:1234/v1":      "http://127.0.0.1:1234/api/pricing",
		"https://example.com/prefix/v1": "https://example.com/api/pricing",
	}
	for in, want := range cases {
		if got := pricingURLFor(in); got != want {
			t.Errorf("pricingURLFor(%q) = %q, want %q", in, got, want)
		}
	}
	if got := pricingURLFor(""); got != "https://api.starss.cc/api/pricing" {
		t.Errorf("pricingURLFor(empty) = %q", got)
	}
}

func TestHelpModelListDynamic(t *testing.T) {
	var gotPath string
	srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[
			{"model_name":"vendor/image-b","description":"测试图像模型 B","tags":"文生图、图像生成","supported_endpoint_types":["openai"]},
			{"model_name":"vendor/chat-only","description":"纯文本聊天模型","tags":"推理,工具","supported_endpoint_types":["openai"]},
			{"model_name":"vendor/image-a","description":"测试图像模型 A","billing_plugin_variants":[{"plugin_key":"image"}],"supported_endpoint_types":["openai"]},
			{"model_name":"openai-upscale/gpt-image-2.6","description":"默认模型描述","billing_plugin_variants":[{"plugin_key":"image"}]}
		]}`)
	})
	res := runCli(t, "", []string{"--help"}, map[string]string{"STARSS_BASE_URL": srv.URL + "/v1"})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stderr=%s", res.exitCode, res.stderr)
	}
	if gotPath != "/api/pricing" {
		t.Errorf("请求路径 = %q, want /api/pricing", gotPath)
	}
	for _, want := range []string{"动态获取", "共 3 个", "openai-upscale/gpt-image-2.6（默认）", "默认模型描述", "vendor/image-a", "测试图像模型 A", "vendor/image-b", "测试图像模型 B"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("动态帮助应包含 %q\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "vendor/chat-only") || strings.Contains(res.stdout, "纯文本聊天模型") {
		t.Errorf("动态模型列表不应包含非图像模型")
	}
	idxDefault := strings.Index(res.stdout, "openai-upscale/gpt-image-2.6（默认）")
	idxA := strings.Index(res.stdout, "vendor/image-a")
	idxB := strings.Index(res.stdout, "vendor/image-b")
	if !(idxDefault >= 0 && idxDefault < idxA && idxA < idxB) {
		t.Errorf("模型顺序应为默认优先再按名称排序: default=%d a=%d b=%d", idxDefault, idxA, idxB)
	}
}

func TestHelpModelListFallbackOnHTTPError(t *testing.T) {
	srv := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	res := runCli(t, "", []string{"--help"}, map[string]string{"STARSS_BASE_URL": srv.URL + "/v1"})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stderr=%s", res.exitCode, res.stderr)
	}
	if !strings.Contains(res.stdout, "动态获取失败") || !strings.Contains(res.stdout, defaultModel) {
		t.Fatalf("帮助应回退显示默认模型: %s", res.stdout)
	}
}
