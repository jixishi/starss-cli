package main

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNormalizeHost(t *testing.T) {
	good := map[string]string{
		"Example.COM":       "example.com",
		"api.statss.cc":     "api.statss.cc",
		"  api.starss.cc. ": "api.starss.cc",
		"a-b.example.com.":  "a-b.example.com",
	}
	for in, want := range good {
		got, err := normalizeHost(in)
		if err != nil || got != want {
			t.Errorf("normalizeHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{"", " ", "bad host", "http://a.com", "a/b", "-bad.com", "bad-.com", "a..b", "a_b.com", "a.com\n1.2.3.4"}
	for _, in := range bad {
		if got, err := normalizeHost(in); err == nil {
			t.Errorf("normalizeHost(%q) = %q, want error", in, got)
		}
	}
}

func TestRewriteHosts(t *testing.T) {
	const host = "example.com"
	const ip = "203.0.113.10"
	const block = "# >>> starss-cli cf-best >>>\n203.0.113.10 example.com\n# <<< starss-cli cf-best <<<\n"
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"empty", "", block},
		{"append to existing", "127.0.0.1 localhost\n::1 localhost\n", "127.0.0.1 localhost\n::1 localhost\n\n" + block},
		{"replace existing mapping", "203.0.113.99 example.com\n127.0.0.1 localhost\n", "127.0.0.1 localhost\n\n" + block},
		{"preserve other hosts on same line", "203.0.113.99 example.com other.com # note\n", "203.0.113.99 other.com # note\n\n" + block},
		{"preserve commented mapping", "# 203.0.113.99 example.com\n127.0.0.1 localhost\n", "# 203.0.113.99 example.com\n127.0.0.1 localhost\n\n" + block},
		{"case insensitive removal", "203.0.113.99 EXAMPLE.COM\n", block},
		{"tabs and multiple spaces", "203.0.113.99\t example.com\tother.com\n", "203.0.113.99 other.com\n\n" + block},
		{"replace managed block", "127.0.0.1 localhost\n\n# >>> starss-cli cf-best >>>\n203.0.113.1 example.com\n# <<< starss-cli cf-best <<<\n", "127.0.0.1 localhost\n\n" + block},
		{"crlf preserved", "127.0.0.1 localhost\r\n203.0.113.99 example.com\r\n", "127.0.0.1 localhost\r\n\r\n# >>> starss-cli cf-best >>>\r\n203.0.113.10 example.com\r\n# <<< starss-cli cf-best <<<\r\n"},
		{"non-host line untouched", "garbage example.com\n", "garbage example.com\n\n" + block},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := rewriteHosts(tc.content, host, ip)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("rewriteHosts mismatch\n--- got ---\n%s\n--- want ---\n%s", got, tc.want)
			}
		})
	}
	t.Run("invalid host", func(t *testing.T) {
		if _, err := rewriteHosts("", "bad host", ip); err == nil {
			t.Fatal("无效域名应报错")
		}
	})
	t.Run("invalid ip", func(t *testing.T) {
		if _, err := rewriteHosts("", host, "not-an-ip"); err == nil {
			t.Fatal("无效 IP 应报错")
		}
		if _, err := rewriteHosts("", host, "2001:db8::1"); err == nil {
			t.Fatal("IPv6 应报错")
		}
	})
}

func TestApplyHostsEntry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	original := "127.0.0.1 localhost\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, backup, err := applyHostsEntry(path, "example.com", "203.0.113.10")
	if err != nil || !changed {
		t.Fatalf("first apply changed=%v backup=%q err=%v", changed, backup, err)
	}
	if backup != path+".starss-cli.bak" {
		t.Fatalf("backup = %q", backup)
	}
	bak, err := os.ReadFile(backup)
	if err != nil || string(bak) != original {
		t.Fatalf("backup content = %q, err=%v", string(bak), err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "203.0.113.10 example.com") {
		t.Fatalf("hosts 未写入映射: %s", string(data))
	}
	if strings.Count(string(data), cfBlockStart) != 1 {
		t.Fatalf("hosts 标记块数量错误: %s", string(data))
	}
	changed, backup, err = applyHostsEntry(path, "example.com", "203.0.113.20")
	if err != nil || !changed {
		t.Fatalf("second apply changed=%v backup=%q err=%v", changed, backup, err)
	}
	data, _ = os.ReadFile(path)
	if strings.Count(string(data), cfBlockStart) != 1 || !strings.Contains(string(data), "203.0.113.20 example.com") || strings.Contains(string(data), "203.0.113.10 example.com") {
		t.Fatalf("第二次更新不正确: %s", string(data))
	}
	etAl, _ := os.ReadFile(backup)
	if string(etAl) != original {
		t.Fatalf("备份应保留最初内容: %q", string(etAl))
	}
	changed, backup, err = applyHostsEntry(path, "example.com", "203.0.113.20")
	if err != nil || changed || backup != "" {
		t.Fatalf("相同映射 changed=%v backup=%q err=%v; want false empty nil", changed, backup, err)
	}
	missing := filepath.Join(dir, "newhosts")
	changed, backup, err = applyHostsEntry(missing, "example.com", "203.0.113.30")
	if err != nil || !changed || backup != "" {
		t.Fatalf("new file changed=%v backup=%q err=%v", changed, backup, err)
	}
	if _, err := os.Stat(path + ".starss-cli.bak"); err != nil {
		t.Fatalf("backup 文件丢失: %v", err)
	}
}

func TestParseCIDRsAndGenerateCandidates(t *testing.T) {
	cidrs, err := parseCIDRs("# comment\n\n192.0.2.0/24\n 198.51.100.0/24 \n")
	if err != nil || len(cidrs) != 2 {
		t.Fatalf("parseCIDRs = %v, %v", cidrs, err)
	}
	for _, bad := range []string{"", "# only comment", "not-a-cidr", "2001:db8::/32", "10.0.0.0/33"} {
		if _, err := parseCIDRs(bad); err == nil {
			t.Errorf("parseCIDRs(%q) 应报错", bad)
		}
	}
	c1, err := generateCandidates(cidrs, 10)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := generateCandidates(cidrs, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(c1) != 10 {
		t.Fatalf("candidates len = %d, want 10", len(c1))
	}
	if strings.Join(c1, ",") != strings.Join(c2, ",") {
		t.Fatal("候选生成应为确定性")
	}
	ranges, _ := parseIPv4Ranges(cidrs)
	seen := map[string]bool{}
	for _, s := range c1 {
		if seen[s] {
			t.Errorf("重复候选 %s", s)
		}
		seen[s] = true
		ip := net.ParseIP(s).To4()
		if ip == nil {
			t.Fatalf("非 IPv4 候选: %s", s)
		}
		v := ipToUint32(ip)
		inRange := false
		for _, r := range ranges {
			start := uint64(r.hostStart)
			if uint64(v) >= start && uint64(v) < start+r.hostCount {
				inRange = true
				break
			}
		}
		if !inRange {
			t.Errorf("候选 %s 不在可用主机范围内", s)
		}
	}
	if got, err := generateCandidates(cidrs, 1); err != nil || len(got) != 1 {
		t.Fatalf("samples=1 got %v, %v", got, err)
	}
	if _, err := generateCandidates(cidrs, 0); err == nil {
		t.Fatal("samples=0 应报错")
	}
	embedded, err := parseCIDRs(embeddedCFRanges)
	if err != nil || len(embedded) < 10 {
		t.Fatalf("内置 Cloudflare IP 段无效: count=%d err=%v", len(embedded), err)
	}
}

func TestLoadCandidateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ips.txt")
	content := "# candidates\n203.0.113.10\n203.0.113.10 # dup\n\n203.0.113.20\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := loadCandidateFile(path)
	if err != nil || len(got) != 2 || got[0] != "203.0.113.10" || got[1] != "203.0.113.20" {
		t.Fatalf("loadCandidateFile = %v, %v", got, err)
	}
	if _, err := loadCandidateFile(filepath.Join(dir, "missing.txt")); err == nil {
		t.Fatal("缺失文件应报错")
	}
	badPath := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(badPath, []byte("not-an-ip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCandidateFile(badPath); err == nil {
		t.Fatal("非法 IP 应报错")
	}
	emptyPath := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyPath, []byte("# empty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCandidateFile(emptyPath); err == nil {
		t.Fatal("空候选文件应报错")
	}
}

func tlsTestServer(t *testing.T, handler http.Handler) (*httptest.Server, *tls.Config, int) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	cfg := &tls.Config{RootCAs: pool, ServerName: "example.com"}
	return srv, cfg, port
}

func TestProbeIP(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		_, tlsCfg, port := tlsTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.Host, "example.com") {
				t.Errorf("Host = %q", r.Host)
			}
			if r.URL.Path != "/api/status" {
				t.Errorf("path = %q", r.URL.Path)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"success":true}`)
		}))
		opts := cfOptions{host: "example.com", port: port, path: "/api/status", timeout: 2 * time.Second}
		res := probeIP("127.0.0.1", opts, tlsCfg)
		if res.Err != nil || res.Latency <= 0 {
			t.Fatalf("probeIP = %+v", res)
		}
		opts.path = "api/status"
		if res := probeIP("127.0.0.1", opts, tlsCfg); res.Err != nil {
			t.Fatalf("缺少前导 / 的路径应自动补全: %+v", res)
		}
	})
	t.Run("http 404 fails", func(t *testing.T) {
		_, tlsCfg, port := tlsTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		opts := cfOptions{host: "example.com", port: port, path: "/api/status", timeout: 2 * time.Second}
		res := probeIP("127.0.0.1", opts, tlsCfg)
		if res.Err == nil || !strings.Contains(res.Err.Error(), "HTTP 404") {
			t.Fatalf("probeIP = %+v, want HTTP 404", res)
		}
	})
	t.Run("timeout fails", func(t *testing.T) {
		_, tlsCfg, port := tlsTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}))
		opts := cfOptions{host: "example.com", port: port, path: "/api/status", timeout: 80 * time.Millisecond}
		res := probeIP("127.0.0.1", opts, tlsCfg)
		if res.Err == nil {
			t.Fatalf("超时应失败: %+v", res)
		}
	})
	t.Run("connection refused fails", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		opts := cfOptions{host: "example.com", port: port, path: "/api/status", timeout: 500 * time.Millisecond}
		res := probeIP("127.0.0.1", opts, nil)
		if res.Err == nil {
			t.Fatalf("连接拒绝应失败: %+v", res)
		}
	})
}

func TestRunCFTestsAndRetest(t *testing.T) {
	_, tlsCfg, port := tlsTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	opts := cfOptions{host: "example.com", port: port, path: "/api/status", timeout: 2 * time.Second, concurrency: 4, top: 2}
	results := runCFTests([]string{"127.0.0.1", "127.0.0.2", "127.0.0.3"}, opts, tlsCfg)
	if len(results) != 1 || results[0].IP != "127.0.0.1" {
		t.Fatalf("runCFTests = %+v", results)
	}
	refined := retestTop(results, opts, tlsCfg)
	if len(refined) != 1 || refined[0].IP != "127.0.0.1" || refined[0].Latency <= 0 {
		t.Fatalf("retestTop = %+v", refined)
	}
}

func TestCFHelpAndValidation(t *testing.T) {
	res := runCli(t, "", []string{"cf", "--help"}, nil)
	if res.exitCode != 0 {
		t.Fatalf("cf --help exit=%d stderr=%s", res.exitCode, res.stderr)
	}
	for _, want := range []string{"用法: starss-cli cf", "-host", "-hosts", "-samples", "-concurrency", "-timeout", "-dry-run", "-candidates", "-ranges-file", "Cloudflare"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("cf --help 应包含 %q", want)
		}
	}
	global := runCli(t, "", []string{"--help"}, nil)
	if !strings.Contains(global.stdout, "starss-cli cf") {
		t.Errorf("全局帮助应包含 cf 子命令")
	}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"positional arg", []string{"cf", "extra"}, "位置参数"},
		{"invalid host", []string{"cf", "--host", "bad host"}, "无效的域名"},
		{"samples zero", []string{"cf", "--samples", "0"}, "samples"},
		{"concurrency zero", []string{"cf", "--concurrency", "0"}, "concurrency"},
		{"timeout zero", []string{"cf", "--timeout", "0s"}, "timeout"},
		{"top too high", []string{"cf", "--top", "21"}, "top"},
		{"missing candidate file", []string{"cf", "--candidates", "missing.txt"}, "读取候选 IP 文件失败"},
		{"missing ranges file", []string{"cf", "--ranges-file", "missing.txt"}, "读取 CIDR 文件失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			r := runCli(t, dir, tc.args, nil)
			if r.exitCode != 1 || !strings.Contains(r.stderr, tc.want) {
				t.Fatalf("exit=%d stderr=%s, want contains %q", r.exitCode, r.stderr, tc.want)
			}
		})
	}
}

func TestCFDryRunWithLocalTLS(t *testing.T) {
	_, tlsCfg, port := tlsTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hosts"), []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := cfOptions{host: "example.com", port: port, path: "/api/status", timeout: 2 * time.Second, concurrency: 2, top: 1}
	results := runCFTests([]string{"127.0.0.1"}, opts, tlsCfg)
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	final := retestTop(results, opts, tlsCfg)
	if len(final) != 1 {
		t.Fatalf("final = %+v", final)
	}
	changed, backup, err := applyHostsEntry(filepath.Join(dir, "hosts"), opts.host, final[0].IP)
	if err != nil || !changed || backup == "" {
		t.Fatalf("apply changed=%v backup=%q err=%v", changed, backup, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "hosts"))
	if !strings.Contains(string(data), "127.0.0.1 example.com") {
		t.Fatalf("hosts 内容不符: %s", string(data))
	}
}

func TestLiveCFBest(t *testing.T) {
	liveKey(t)
	res := runCli(t, "", []string{"cf", "--samples", "32", "--timeout", "2s", "--dry-run"}, map[string]string{"STARSS_LIVE_TEST": "1", "STARSS_API_KEY": "dummy"})
	if res.exitCode != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", res.exitCode, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout, "优选结果") || !strings.Contains(res.stdout, "dry-run") {
		t.Fatalf("unexpected stdout: %s", res.stdout)
	}
}
