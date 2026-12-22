package main

import (
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed cf_ranges.txt
var embeddedCFRanges string

const (
	cfRangesURL          = "https://www.cloudflare.com/ips-v4"
	cfDefaultHost        = "api.starss.cc"
	cfDefaultPath        = "/api/status"
	cfDefaultPort        = 443
	cfDefaultSamples     = 512
	cfDefaultConcurrency = 32
	cfDefaultTimeout     = 3 * time.Second
	cfDefaultTop         = 5
	cfMaxSamples         = 4096
	cfMaxConcurrency     = 256
	cfMaxTop             = 20
	cfBlockStart         = "# >>> starss-cli cf-best >>>"
	cfBlockEnd           = "# <<< starss-cli cf-best <<<"
)

type cfOptions struct {
	host          string
	hostsPath     string
	samples       int
	concurrency   int
	timeout       time.Duration
	path          string
	port          int
	dryRun        bool
	top           int
	candidateFile string
	rangesFile    string
}

type cfResult struct {
	IP      string
	Latency time.Duration
	Err     error
}

type cfIPv4Range struct {
	hostStart uint32
	hostCount uint64
}

func defaultHostsPath() string {
	if runtime.GOOS == "windows" {
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = "C:\\Windows"
		}
		return filepath.Join(root, "System32", "drivers", "etc", "hosts")
	}
	return "/etc/hosts"
}

func normalizeHost(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	h = strings.TrimSuffix(h, ".")
	if h == "" || len(h) > 253 {
		return "", fmt.Errorf("无效的域名: %q", raw)
	}
	for _, label := range strings.Split(h, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("无效的域名: %q", raw)
		}
		for _, r := range label {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
				return "", fmt.Errorf("无效的域名: %q", raw)
			}
		}
	}
	return h, nil
}

func parseCIDRs(text string) ([]string, error) {
	var cidrs []string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ip, _, err := net.ParseCIDR(line)
		if err != nil {
			return nil, fmt.Errorf("无效的 CIDR %q: %v", line, err)
		}
		if ip.To4() == nil {
			return nil, fmt.Errorf("仅支持 IPv4 CIDR: %q", line)
		}
		cidrs = append(cidrs, line)
	}
	if len(cidrs) == 0 {
		return nil, errors.New("没有可用的 IPv4 CIDR")
	}
	return cidrs, nil
}

func ipToUint32(ip net.IP) uint32 {
	return binary.BigEndian.Uint32(ip.To4())
}

func uint32ToIP(v uint32) net.IP {
	return net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

func parseIPv4Ranges(cidrs []string) ([]cfIPv4Range, error) {
	ranges := make([]cfIPv4Range, 0, len(cidrs))
	for _, cidr := range cidrs {
		ip, ipnet, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("无效的 CIDR %q: %v", cidr, err)
		}
		if ip.To4() == nil {
			return nil, fmt.Errorf("仅支持 IPv4 CIDR: %q", cidr)
		}
		ones, bits := ipnet.Mask.Size()
		if bits != 32 || ones < 1 {
			return nil, fmt.Errorf("不支持的 CIDR %q", cidr)
		}
		total := uint64(1) << uint(32-ones)
		start := uint64(ipToUint32(ipnet.IP.To4()))
		hostStart := start
		hostCount := total
		if total > 2 {
			hostStart = start + 1
			hostCount = total - 2
		}
		ranges = append(ranges, cfIPv4Range{hostStart: uint32(hostStart), hostCount: hostCount})
	}
	return ranges, nil
}

func generateCandidates(cidrs []string, samples int) ([]string, error) {
	if samples < 1 {
		return nil, errors.New("采样数量必须大于 0")
	}
	ranges, err := parseIPv4Ranges(cidrs)
	if err != nil {
		return nil, err
	}
	var totalHosts uint64
	for _, r := range ranges {
		totalHosts += r.hostCount
	}
	counts := make([]int, len(ranges))
	if samples < len(ranges) {
		for i := 0; i < samples; i++ {
			counts[(i*len(ranges))/samples]++
		}
	} else {
		for i := range ranges {
			counts[i] = 1
		}
		rem := samples - len(ranges)
		type fracItem struct {
			idx  int
			frac float64
		}
		fracs := make([]fracItem, 0, len(ranges))
		used := 0
		for i, r := range ranges {
			exact := float64(rem) * float64(r.hostCount) / float64(totalHosts)
			base := int(exact)
			counts[i] += base
			used += base
			fracs = append(fracs, fracItem{idx: i, frac: exact - float64(base)})
		}
		sort.SliceStable(fracs, func(i, j int) bool {
			if fracs[i].frac == fracs[j].frac {
				return fracs[i].idx < fracs[j].idx
			}
			return fracs[i].frac > fracs[j].frac
		})
		leftover := rem - used
		for i := 0; i < leftover; i++ {
			counts[fracs[i%len(fracs)].idx]++
		}
	}
	seen := map[string]bool{}
	candidates := make([]string, 0, samples)
	for i, r := range ranges {
		k := counts[i]
		if k <= 0 {
			continue
		}
		if uint64(k) > r.hostCount {
			k = int(r.hostCount)
		}
		for j := 0; j < k; j++ {
			offset := (uint64(2*j+1) * r.hostCount) / uint64(2*k)
			if offset >= r.hostCount {
				offset = r.hostCount - 1
			}
			ip := uint32ToIP(uint32(uint64(r.hostStart) + offset)).String()
			if !seen[ip] {
				seen[ip] = true
				candidates = append(candidates, ip)
			}
		}
	}
	return candidates, nil
}

func loadCandidateFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取候选 IP 文件失败 %s: %v", path, err)
	}
	seen := map[string]bool{}
	var candidates []string
	for _, raw := range strings.Split(string(data), "\n") {
		line := raw
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		ip := net.ParseIP(line)
		if ip == nil || ip.To4() == nil {
			return nil, fmt.Errorf("候选文件包含无效 IPv4: %q", line)
		}
		v := ip.To4().String()
		if !seen[v] {
			seen[v] = true
			candidates = append(candidates, v)
		}
	}
	if len(candidates) == 0 {
		return nil, errors.New("候选 IP 文件为空")
	}
	return candidates, nil
}

func loadCFCIDRs(rangesFile string) ([]string, string, error) {
	if strings.TrimSpace(rangesFile) != "" {
		data, err := os.ReadFile(rangesFile)
		if err != nil {
			return nil, "", fmt.Errorf("读取 CIDR 文件失败 %s: %v", rangesFile, err)
		}
		cidrs, err := parseCIDRs(string(data))
		if err != nil {
			return nil, "", err
		}
		return cidrs, rangesFile, nil
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(cfRangesURL)
	if err == nil {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if readErr == nil && resp.StatusCode == http.StatusOK {
			if cidrs, parseErr := parseCIDRs(string(body)); parseErr == nil {
				return cidrs, "Cloudflare 官方列表", nil
			}
		}
	}
	cidrs, parseErr := parseCIDRs(embeddedCFRanges)
	if parseErr != nil {
		return nil, "", fmt.Errorf("获取 Cloudflare IP 段失败且内置快照无效: %v", parseErr)
	}
	return cidrs, "内置快照", nil
}

func newProbeTransport(ip string, opts cfOptions, tlsCfg *tls.Config) *http.Transport {
	port := strconv.Itoa(opts.port)
	dialer := &net.Dialer{Timeout: opts.timeout, KeepAlive: 30 * time.Second}
	cfg := tlsCfg
	if cfg == nil {
		cfg = &tls.Config{ServerName: opts.host, MinVersion: tls.VersionTLS12}
	}
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip, port))
		},
		TLSClientConfig:       cfg,
		TLSHandshakeTimeout:   opts.timeout,
		ResponseHeaderTimeout: opts.timeout,
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     true,
	}
}

func probeIP(ip string, opts cfOptions, tlsCfg *tls.Config) cfResult {
	start := time.Now()
	transport := newProbeTransport(ip, opts, tlsCfg)
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   opts.timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	hostPort := opts.host
	if opts.port != 443 {
		hostPort = net.JoinHostPort(opts.host, strconv.Itoa(opts.port))
	}
	path := opts.path
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	req, err := http.NewRequest(http.MethodGet, "https://"+hostPort+path, nil)
	if err != nil {
		return cfResult{IP: ip, Err: err}
	}
	req.Header.Set("User-Agent", "starss-cli/1.0")
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		return cfResult{IP: ip, Err: err}
	}
	latency := time.Since(start)
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return cfResult{IP: ip, Err: fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	return cfResult{IP: ip, Latency: latency}
}

func runCFTests(candidates []string, opts cfOptions, tlsCfg *tls.Config) []cfResult {
	workers := opts.concurrency
	if workers > len(candidates) {
		workers = len(candidates)
	}
	if workers < 1 {
		workers = 1
	}
	jobs := make(chan string)
	results := make(chan cfResult, len(candidates))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ip := range jobs {
				results <- probeIP(ip, opts, tlsCfg)
			}
		}()
	}
	for _, ip := range candidates {
		jobs <- ip
	}
	close(jobs)
	wg.Wait()
	close(results)
	ok := make([]cfResult, 0, len(candidates))
	for r := range results {
		if r.Err == nil && r.Latency > 0 {
			ok = append(ok, r)
		}
	}
	sort.Slice(ok, func(i, j int) bool {
		if ok[i].Latency == ok[j].Latency {
			return ok[i].IP < ok[j].IP
		}
		return ok[i].Latency < ok[j].Latency
	})
	return ok
}

func retestTop(ok []cfResult, opts cfOptions, tlsCfg *tls.Config) []cfResult {
	n := opts.top
	if n > len(ok) {
		n = len(ok)
	}
	if n < 1 {
		return nil
	}
	refined := make([]cfResult, 0, n)
	for _, cand := range ok[:n] {
		var lats []time.Duration
		for i := 0; i < 3; i++ {
			r := probeIP(cand.IP, opts, tlsCfg)
			if r.Err == nil && r.Latency > 0 {
				lats = append(lats, r.Latency)
			}
		}
		if len(lats) == 0 {
			continue
		}
		sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
		refined = append(refined, cfResult{IP: cand.IP, Latency: lats[len(lats)/2]})
	}
	sort.Slice(refined, func(i, j int) bool {
		if refined[i].Latency == refined[j].Latency {
			return refined[i].IP < refined[j].IP
		}
		return refined[i].Latency < refined[j].Latency
	})
	return refined
}

func stripHostFromLine(line, host string) (string, bool) {
	hashIdx := strings.IndexByte(line, '#')
	codePart := line
	commentPart := ""
	if hashIdx >= 0 {
		codePart = line[:hashIdx]
		commentPart = line[hashIdx:]
	}
	if strings.TrimSpace(codePart) == "" {
		return line, true
	}
	fields := strings.Fields(codePart)
	if len(fields) < 2 || net.ParseIP(fields[0]) == nil {
		return line, true
	}
	remaining := make([]string, 0, len(fields)-1)
	found := false
	for _, f := range fields[1:] {
		if strings.EqualFold(f, host) {
			found = true
			continue
		}
		remaining = append(remaining, f)
	}
	if !found {
		return line, true
	}
	if len(remaining) == 0 {
		return "", false
	}
	rebuilt := fields[0] + " " + strings.Join(remaining, " ")
	if commentPart != "" {
		rebuilt += " " + commentPart
	}
	return rebuilt, true
}

func rewriteHosts(content, host, ip string) (string, error) {
	normalizedHost, err := normalizeHost(host)
	if err != nil {
		return "", err
	}
	parsedIP := net.ParseIP(strings.TrimSpace(ip))
	if parsedIP == nil || parsedIP.To4() == nil {
		return "", fmt.Errorf("无效的 IPv4 地址: %q", ip)
	}
	ipv4 := parsedIP.To4().String()
	newline := "\n"
	if strings.Contains(content, "\r\n") {
		newline = "\r\n"
	}
	rawLines := strings.Split(content, "\n")
	if len(rawLines) > 0 && rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}
	out := make([]string, 0, len(rawLines)+3)
	inBlock := false
	for _, raw := range rawLines {
		line := strings.TrimSuffix(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == cfBlockStart {
			inBlock = true
			continue
		}
		if inBlock {
			if trimmed == cfBlockEnd {
				inBlock = false
			}
			continue
		}
		if trimmed == cfBlockEnd {
			continue
		}
		newLine, keep := stripHostFromLine(line, normalizedHost)
		if keep {
			out = append(out, newLine)
		}
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	if len(out) > 0 {
		out = append(out, "")
	}
	out = append(out, cfBlockStart, ipv4+" "+normalizedHost, cfBlockEnd)
	return strings.Join(out, newline) + newline, nil
}

func applyHostsEntry(path, host, ip string) (bool, string, error) {
	data, err := os.ReadFile(path)
	existed := true
	if err != nil {
		if os.IsNotExist(err) {
			existed = false
			data = []byte{}
		} else {
			return false, "", fmt.Errorf("读取 hosts 失败 %s: %v", path, err)
		}
	}
	original := string(data)
	newContent, err := rewriteHosts(original, host, ip)
	if err != nil {
		return false, "", err
	}
	if newContent == original {
		return false, "", nil
	}
	backupPath := ""
	if existed {
		backupPath = path + ".starss-cli.bak"
		if _, statErr := os.Stat(backupPath); os.IsNotExist(statErr) {
			if err := os.WriteFile(backupPath, data, 0o644); err != nil {
				return false, "", fmt.Errorf("写入 hosts 备份失败 %s: %v", backupPath, err)
			}
		} else if statErr != nil {
			return false, "", fmt.Errorf("检查 hosts 备份失败 %s: %v", backupPath, statErr)
		}
	}
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(path); statErr == nil {
		mode = info.Mode().Perm()
	}
	if err := os.WriteFile(path, []byte(newContent), mode); err != nil {
		return false, "", fmt.Errorf("写入 hosts 失败 %s: %v", path, err)
	}
	return true, backupPath, nil
}

func runCF(args []string) {
	opts := cfOptions{
		host:        cfDefaultHost,
		hostsPath:   defaultHostsPath(),
		samples:     cfDefaultSamples,
		concurrency: cfDefaultConcurrency,
		timeout:     cfDefaultTimeout,
		path:        cfDefaultPath,
		port:        cfDefaultPort,
		top:         cfDefaultTop,
	}
	fs := flag.NewFlagSet("cf", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	fs.StringVar(&opts.host, "host", cfDefaultHost, "要写入 hosts 的域名（默认 "+cfDefaultHost+"）")
	fs.StringVar(&opts.hostsPath, "hosts", opts.hostsPath, "hosts 文件路径（默认系统 hosts）")
	fs.IntVar(&opts.samples, "samples", cfDefaultSamples, "从 Cloudflare 官方 IP 段采样的 IP 数量 (1-4096)")
	fs.IntVar(&opts.concurrency, "concurrency", cfDefaultConcurrency, "并发测速数 (1-256)")
	fs.DurationVar(&opts.timeout, "timeout", cfDefaultTimeout, "单个 IP 测速超时（如 3s）")
	fs.StringVar(&opts.path, "path", cfDefaultPath, "用于验证的 HTTPS 路径")
	fs.IntVar(&opts.port, "port", cfDefaultPort, "HTTPS 端口")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "只测速并打印结果，不写入 hosts")
	fs.IntVar(&opts.top, "top", cfDefaultTop, "复测并显示前 N 个候选 (1-20)")
	fs.StringVar(&opts.candidateFile, "candidates", "", "可选：自定义候选 IP 文件（每行一个 IPv4）")
	fs.StringVar(&opts.rangesFile, "ranges-file", "", "可选：自定义 Cloudflare IPv4 CIDR 文件")
	fs.Usage = func() {
		fmt.Fprintf(os.Stdout, "用法: starss-cli cf [options]\n\n")
		fmt.Fprintf(os.Stdout, "自动从 Cloudflare 官方 IPv4 段采样候选 IP，通过 TLS 握手与 HTTPS 请求测速，\n")
		fmt.Fprintf(os.Stdout, "选取最优 IP 并写入 hosts（标记块管理，写前备份）。\n\n")
		fs.PrintDefaults()
	}
	positional, err := parseFlags(fs, args, valueFlagNames(fs))
	if err != nil {
		exitOnParseError(err)
	}
	if len(positional) > 0 {
		die("cf 不接受位置参数；请使用 --host <域名>")
	}
	host, err := normalizeHost(opts.host)
	if err != nil {
		die(err)
	}
	opts.host = host
	if opts.samples < 1 || opts.samples > cfMaxSamples {
		die(fmt.Sprintf("--samples 必须在 1 到 %d 之间", cfMaxSamples))
	}
	if opts.concurrency < 1 || opts.concurrency > cfMaxConcurrency {
		die(fmt.Sprintf("--concurrency 必须在 1 到 %d 之间", cfMaxConcurrency))
	}
	if opts.timeout <= 0 || opts.timeout > time.Minute {
		die("--timeout 必须大于 0 且不超过 1m")
	}
	if opts.port < 1 || opts.port > 65535 {
		die("--port 必须在 1 到 65535 之间")
	}
	if opts.top < 1 || opts.top > cfMaxTop {
		die(fmt.Sprintf("--top 必须在 1 到 %d 之间", cfMaxTop))
	}
	if !strings.HasPrefix(opts.path, "/") {
		opts.path = "/" + opts.path
	}
	if strings.ContainsAny(opts.path, " \t\r\n") {
		die("--path 不能包含空白字符")
	}
	var candidates []string
	var source string
	if strings.TrimSpace(opts.candidateFile) != "" {
		candidates, err = loadCandidateFile(opts.candidateFile)
		source = opts.candidateFile
	} else {
		var cidrs []string
		cidrs, source, err = loadCFCIDRs(opts.rangesFile)
		if err == nil {
			candidates, err = generateCandidates(cidrs, opts.samples)
		}
	}
	if err != nil {
		die(err)
	}
	fmt.Printf("🔍 正在测试 Cloudflare 优选 IP: host=%s, 候选=%d, 并发=%d, 超时=%s, 来源=%s\n", opts.host, len(candidates), opts.concurrency, opts.timeout, source)
	started := time.Now()
	results := runCFTests(candidates, opts, nil)
	elapsed := time.Since(started).Round(time.Millisecond)
	if len(results) == 0 {
		die(fmt.Sprintf("没有找到可用 IP（共测试 %d 个，耗时 %s）；请确认域名已接入 Cloudflare，或增大 --samples/--timeout", len(candidates), elapsed))
	}
	fmt.Printf("✅ 可用 IP: %d/%d，初测耗时 %s\n", len(results), len(candidates), elapsed)
	final := retestTop(results, opts, nil)
	if len(final) == 0 {
		final = results
	}
	fmt.Println("🏆 优选结果:")
	for i, r := range final {
		fmt.Printf("  %d. %s  %s\n", i+1, r.IP, r.Latency.Round(time.Millisecond))
	}
	best := final[0]
	if opts.dryRun {
		fmt.Printf("🧪 dry-run: 未写入 hosts；将写入: %s %s\n", best.IP, opts.host)
		return
	}
	changed, backupPath, err := applyHostsEntry(opts.hostsPath, opts.host, best.IP)
	if err != nil {
		die(fmt.Sprintf("%v\n提示: Windows 请以管理员身份运行终端或检查 hosts 文件写权限；也可用 --hosts 指定其他文件", err))
	}
	if !changed {
		fmt.Printf("✅ hosts 已包含相同映射，无需修改: %s -> %s (%s)\n", opts.host, best.IP, opts.hostsPath)
		return
	}
	fmt.Printf("✅ 已写入 hosts: %s\n   %s -> %s (%s)\n", opts.hostsPath, opts.host, best.IP, best.Latency.Round(time.Millisecond))
	if backupPath != "" {
		fmt.Printf("   原文件备份: %s\n", backupPath)
	}
}
