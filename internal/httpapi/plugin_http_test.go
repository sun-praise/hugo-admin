package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sun-praise/hugo-admin/v3/internal/plugin"
	"github.com/sun-praise/hugo-admin/v3/internal/posts"
)

// newPluginTestServer 构建真 testplugin 二进制并注入 manager。
func newPluginTestServer(t *testing.T) (*httptest.Server, *plugin.Manager) {
	srv, mgr, _ := newPluginTestServerWithDir(t)
	return srv, mgr
}

// newPluginTestServerWithDir 同 newPluginTestServer，额外返回 contentDir
// 供断言本地文件是否落盘。
func newPluginTestServerWithDir(t *testing.T) (*httptest.Server, *plugin.Manager, string) {
	t.Helper()
	base := t.TempDir()
	pluginDir := filepath.Join(base, "plugins", "test-plugin")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.toml"), []byte(`
[plugin]
name = "test-plugin"
version = "1.0.0"
entry = "testplugin"
description = "测试插件"
[capabilities]
image_upload = true
tts_generation = true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(pluginDir, "testplugin")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/testplugin")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建测试插件失败: %v\n%s", err, out)
	}
	os.Chmod(bin, 0o755)

	mgr := plugin.NewManager(base)
	mgr.StartAll()
	t.Cleanup(mgr.StopAll)

	contentDir := t.TempDir()
	os.MkdirAll(filepath.Join(contentDir, "post"), 0o755)
	os.WriteFile(filepath.Join(contentDir, "post", "a.md"), []byte("# A\n"), 0o644)
	ts := newTestServerOpts(t, contentDir, Options{Plugins: mgr})
	return ts, mgr, contentDir
}

func TestPluginEndpoints(t *testing.T) {
	srv, _ := newPluginTestServer(t)
	base := srv.URL
	client := newLoggedClient(t, base)

	// 列表
	status, body := doJSON(t, client, "GET", base+"/api/plugins", nil)
	if status != 200 || body["success"] != true {
		t.Fatalf("list = %d %#v", status, body)
	}
	plugins := body["plugins"].([]any)
	if len(plugins) != 1 {
		t.Fatalf("plugins = %#v", plugins)
	}
	p := plugins[0].(map[string]any)
	if p["name"] != "test-plugin" || p["status"] != "running" || p["enabled"] != true {
		t.Fatalf("plugin = %#v", p)
	}

	// config-schema（gRPC）
	status, body = doJSON(t, client, "GET", base+"/api/plugins/test-plugin/config-schema", nil)
	if status != 200 {
		t.Fatalf("schema = %d %#v", status, body)
	}
	schema := body["schema"].(map[string]any)
	if schema["type"] != "object" {
		t.Fatalf("schema = %#v", schema)
	}

	// config 写读
	status, body = doJSON(t, client, "PUT", base+"/api/plugins/test-plugin/config",
		map[string]any{"api_key": "k-1"})
	if status != 200 || body["message"] != "Configuration saved" {
		t.Fatalf("set config = %d %#v", status, body)
	}
	_, body = doJSON(t, client, "GET", base+"/api/plugins/test-plugin/config", nil)
	if body["config"].(map[string]any)["api_key"] != "k-1" {
		t.Fatalf("config = %#v", body)
	}

	// 未知插件 404
	status, _ = doJSON(t, client, "GET", base+"/api/plugins/none/config", nil)
	if status != 404 {
		t.Fatalf("404 = %d", status)
	}
}

func TestImageUploadViaPluginCDN(t *testing.T) {
	srv, _ := newPluginTestServer(t)
	base := srv.URL
	client := newLoggedClient(t, base)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "cdn图.png")
	fw.Write(bytes.Repeat([]byte{1}, 100))
	mw.WriteField("article_path", "post/a.md")
	mw.Close()

	resp, err := client.Post(base+"/api/image/upload", mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	// 插件上传优先：URL 来自插件（CDN），而非本地 pics/
	if body["url"] != "https://cdn.test-plugin.example.com/cdn图.png" {
		t.Fatalf("url = %#v（应走插件 CDN）", body)
	}

	// 插件直接代理端点也可用
	status, body2 := doJSON(t, client, "DELETE", base+"/api/plugins/test-plugin/image/img-x", nil)
	if status != 200 || body2["message"] != "deleted img-x" {
		t.Fatalf("image delete = %d %#v", status, body2)
	}
}

// 插件上传失败 → 回退本地保存，且文件内容完整（reader 已被插件消费，
// 回退前必须 rewind，否则存出 0 字节文件）。
func TestImageUploadPluginFailFallsBackToLocal(t *testing.T) {
	srv, _, contentDir := newPluginTestServerWithDir(t)
	base := srv.URL
	client := newLoggedClient(t, base)

	payload := bytes.Repeat([]byte{7}, 300*1024) // 跨多个 64KiB chunk
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "fail-cover.png")
	fw.Write(payload)
	mw.WriteField("article_path", "post/a.md")
	mw.Close()

	resp, err := client.Post(base+"/api/image/upload", mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if body["success"] != true || body["url"] != "pics/fail-cover.png" {
		t.Fatalf("插件失败应回退本地: %#v", body)
	}
	saved, err := os.ReadFile(filepath.Join(contentDir, "post", "pics", "fail-cover.png"))
	if err != nil || !bytes.Equal(saved, payload) {
		t.Fatalf("回退落盘内容不完整: len=%d err=%v", len(saved), err)
	}
}

// AI 生成封面与手动上传同一条路：有 image_upload 插件时 URL 来自插件（CDN），
// 不再写本地 pics/（文章仓库通常忽略 pics/，本地封面部署后会 404）。
func TestImageGenCoverViaPluginCDN(t *testing.T) {
	const dataURL = "data:image/png;base64," + "ZmFrZS1wbmctYnl0ZXM="
	overrideCoverEndpoint(t, coverEndpointSrv(t, fmt.Sprintf(
		`{"choices":[{"message":{"images":[{"type":"image_url","image_url":{"url":%q}}]}}]}`, dataURL), 0))
	t.Setenv("OPENROUTER_API_KEY", "test-key")
	t.Setenv("IMAGE_GEN_MODEL", "")

	srv, _, contentDir := newPluginTestServerWithDir(t)
	base := srv.URL
	client := newLoggedClient(t, base)

	status, body := doJSON(t, client, "POST", base+"/api/image/generate-cover", map[string]any{
		"article_path": "post/a.md", "title": "T", "description": "D", "content": "C",
	})
	if status != 200 || body["success"] != true {
		t.Fatalf("生成: %d %#v", status, body)
	}
	url, _ := body["url"].(string)
	if !regexp.MustCompile(`^https://cdn\.test-plugin\.example\.com/cover_\d+_[0-9a-f]{10}\.png$`).MatchString(url) {
		t.Fatalf("url = %q（应走插件 CDN，且文件名带文章哈希与随机后缀）", url)
	}
	if _, err := os.Stat(filepath.Join(contentDir, "post", "pics")); !os.IsNotExist(err) {
		t.Fatalf("插件上传成功后不应写本地 pics/: %v", err)
	}
}

// multipartUpload 构造 /api/image/upload 请求体；partHeader 为 nil 时用
// CreateFormFile（自带 Content-Type: application/octet-stream）。
func multipartUpload(t *testing.T, filename string, payload []byte, partHeader textproto.MIMEHeader) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	var w io.Writer
	if partHeader == nil {
		w, _ = mw.CreateFormFile("file", filename)
	} else {
		w, _ = mw.CreatePart(partHeader)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	mw.WriteField("article_path", "post/a.md")
	mw.Close()
	return mw.FormDataContentType(), &buf
}

// postImage 上传并解析响应。
func postImage(t *testing.T, client *http.Client, base, filename string, payload []byte, partHeader textproto.MIMEHeader) map[string]any {
	t.Helper()
	ct, body := multipartUpload(t, filename, payload, partHeader)
	resp, err := client.Post(base+"/api/image/upload", ct, body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	out["_status"] = resp.StatusCode
	return out
}

// uploadViaPlugin / uploadGeneratedImage 的早退分支：插件名不存在（conn nil）、
// 父 ctx 已取消（建流失败）、无 image_upload 插件、pluginMgr 为 nil。
func TestUploadViaPluginEarlyFailures(t *testing.T) {
	_, mgr, _ := newPluginTestServerWithDir(t)
	s := &Server{pluginMgr: mgr}
	data := bytes.NewReader([]byte("x"))
	ctx := context.Background()

	if url, ok := s.uploadViaPlugin(ctx, "no-such-plugin", "a.png", "image/png", data, "post/a.md"); ok || url != "" {
		t.Fatalf("conn nil 应返回 false: %q %v", url, ok)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if url, ok := s.uploadViaPlugin(cancelled, "test-plugin", "a.png", "image/png", data, "post/a.md"); ok || url != "" {
		t.Fatalf("已取消的 ctx 建流失败应返回 false: %q %v", url, ok)
	}
	empty := plugin.NewManager(t.TempDir())
	for _, srv := range []*Server{{pluginMgr: empty}, {}} {
		if url, ok := srv.uploadGeneratedImage(ctx, "a.png", "image/png", "post/a.md", []byte("x")); ok || url != "" {
			t.Fatalf("无 image_upload 插件应返回 false: %q %v", url, ok)
		}
	}
	// 正常路径：经 test-plugin 返回 CDN URL
	if url, ok := s.uploadGeneratedImage(ctx, "a.png", "image/png", "post/a.md", []byte("x")); !ok || url != "https://cdn.test-plugin.example.com/a.png" {
		t.Fatalf("uploadGeneratedImage = %q %v", url, ok)
	}
}

// 插件不读数据时，ctx 超时让 Send 失败而不是挂满 60s。
func TestUploadViaPluginSendFailsOnCtxTimeout(t *testing.T) {
	_, mgr, _ := newPluginTestServerWithDir(t)
	s := &Server{pluginMgr: mgr}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	payload := bytes.NewReader(bytes.Repeat([]byte{1}, 300*1024)) // 跨多个 64KiB chunk
	url, ok := s.uploadViaPlugin(ctx, "test-plugin", "hang-cover.png", "image/png", payload, "post/a.md")
	if ok || url != "" {
		t.Fatalf("ctx 超时应返回 false: %q %v", url, ok)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("ctx 超时后应立即返回，实际耗时 %v", elapsed)
	}
}

// 插件返回 success 但 url 为空 → 视为失败，回退本地，不把空 url 回给前端。
func TestImageUploadPluginEmptyURLFallsBackToLocal(t *testing.T) {
	srv, _, contentDir := newPluginTestServerWithDir(t)
	client := newLoggedClient(t, srv.URL)
	payload := []byte("png-bytes")

	body := postImage(t, client, srv.URL, "nourl-cover.png", payload, nil)
	if body["_status"] != 200 || body["success"] != true || body["url"] != "pics/nourl-cover.png" {
		t.Fatalf("空 url 应回退本地: %#v", body)
	}
	if saved, err := os.ReadFile(filepath.Join(contentDir, "post", "pics", "nourl-cover.png")); err != nil || string(saved) != string(payload) {
		t.Fatalf("回退文件: %q %v", saved, err)
	}
}

// 插件路径与本地回退同一上限：超限文件不发完，交给回退分支给出统一的大小错误。
func TestImageUploadPluginOversizeFallsBackToLocal(t *testing.T) {
	srv, _, contentDir := newPluginTestServerWithDir(t)
	client := newLoggedClient(t, srv.URL)

	payload := bytes.Repeat([]byte{1}, posts.MaxImageSize+1)
	body := postImage(t, client, srv.URL, "big-cover.png", payload, nil)
	msg, _ := body["message"].(string)
	if body["_status"] != 500 || body["success"] != false || !strings.Contains(msg, "文件大小超出限制") {
		t.Fatalf("超限应返回大小错误而非 CDN url: %#v", body)
	}
	if _, err := os.Stat(filepath.Join(contentDir, "post", "pics", "big-cover.png")); !os.IsNotExist(err) {
		t.Fatalf("超限文件不应落盘: %v", err)
	}
}

// file part 不带 Content-Type 时按 application/octet-stream 发给插件。
func TestImageUploadDefaultMimeWithoutContentType(t *testing.T) {
	srv, _, _ := newPluginTestServerWithDir(t)
	client := newLoggedClient(t, srv.URL)

	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="mime-plain.png"`)
	body := postImage(t, client, srv.URL, "mime-plain.png", []byte("png"), h)
	if body["url"] != "https://cdn.test-plugin.example.com/application_octet-stream/mime-plain.png" {
		t.Fatalf("缺 Content-Type 时应推断为 application/octet-stream: %#v", body)
	}
}

// 插件失败且 rewind 失败 → 明确报错，不落出残缺文件。
func TestImageUploadRewindFailure(t *testing.T) {
	srv, _, contentDir := newPluginTestServerWithDir(t)
	client := newLoggedClient(t, srv.URL)
	old := rewind
	rewind = func(io.Seeker) error { return errors.New("seek broken") }
	t.Cleanup(func() { rewind = old })

	body := postImage(t, client, srv.URL, "fail-cover.png", []byte("png-bytes"), nil)
	msg, _ := body["message"].(string)
	if body["_status"] != 500 || body["success"] != false || !strings.Contains(msg, "重置文件读取位置失败") {
		t.Fatalf("rewind 失败应 500: %#v", body)
	}
	if _, err := os.Stat(filepath.Join(contentDir, "post", "pics", "fail-cover.png")); !os.IsNotExist(err) {
		t.Fatalf("rewind 失败时不应落盘: %v", err)
	}
}

func TestTTSGenerateViaSSE(t *testing.T) {
	srv, _ := newPluginTestServer(t)
	base := srv.URL
	client := newLoggedClient(t, base)

	// 先订阅 SSE 捕获 tts.progress
	sseResp, err := client.Get(base + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	// 发起 TTS 生成（非流式 JSON 结果）
	status, body := doJSON(t, client, "POST", base+"/api/plugins/test-plugin/tts/generate",
		map[string]any{"text": "你好世界", "event_scope": "scope-1"})
	if status != 200 {
		t.Fatalf("tts = %d %#v", status, body)
	}
	if body["url"] != "https://cdn.test-plugin.example.com/audio.mp3" ||
		body["audio_id"] != "audio-1" || body["format"] != "mp3" {
		t.Fatalf("tts result = %#v", body)
	}

	// SSE 帧里应有 tts.progress（带 scope）
	buf := make([]byte, 8192)
	deadline := time.Now().Add(3 * time.Second)
	got := ""
	for time.Now().Before(deadline) {
		n, _ := sseResp.Body.Read(buf)
		if n > 0 {
			got += string(buf[:n])
			if strings.Contains(got, "tts.progress") {
				break
			}
		}
	}
	if !strings.Contains(got, "event: tts.progress") || !strings.Contains(got, `"scope":"scope-1"`) {
		t.Fatalf("SSE 进度帧 = %q", got)
	}

	// 非法 speed → 400
	status, body = doJSON(t, client, "POST", base+"/api/plugins/test-plugin/tts/generate",
		map[string]any{"text": "x", "speed": "abc"})
	if status != 400 || !strings.Contains(body["message"].(string), "无效的参数") {
		t.Fatalf("bad speed = %d %#v", status, body)
	}
}

func newLoggedClient(t *testing.T, base string) *http.Client {
	t.Helper()
	c := &http.Client{}
	jar, _ := cookiejar.New(nil)
	c.Jar = jar
	login(t, c, base)
	return c
}
