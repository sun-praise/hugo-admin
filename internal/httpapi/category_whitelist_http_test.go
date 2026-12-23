package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sun-praise/hugo-admin/v3/internal/ai"
	"github.com/sun-praise/hugo-admin/v3/internal/settings"
)

func TestCategoryWhitelistHTTPFlow(t *testing.T) {
	// 清一次缓存避免其它用例同正文干扰（本用例正文唯一）
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"description\":\"摘要\",\"categories\":[\"随笔\",\"ai\"]}"}}]}`)
	}))
	defer chat.Close()

	contentDir := t.TempDir()
	settingsSvc := settings.NewService(filepath.Join(t.TempDir(), "settings.json"), map[string]string{
		"AI_BASE_URL": chat.URL,
		"AI_MODEL":    "mock-model",
	}, "")
	ts := newTestServerOpts(t, contentDir, Options{
		AIConfig: ai.NewConfigStore(settingsSvc, "test-key"),
		Settings: settingsSvc,
	})
	client := ts.Client()
	login(t, client, ts.URL)

	// 初始白名单为空：保存随笔允许
	status, body := doJSON(t, client, "POST", ts.URL+"/api/file/save", map[string]any{
		"path": "post/open.md", "content": "正文",
		"frontmatter": map[string]any{"title": "open", "draft": true, "categories": []string{"随笔"}},
	})
	if status != 200 || body["success"] != true {
		t.Fatalf("空名单应允许保存: %d %#v", status, body)
	}

	// 设置白名单（字符串形式，兼容中文逗号）
	status, body = doJSON(t, client, "PUT", ts.URL+"/api/settings", map[string]any{
		"settings": map[string]any{"posts": map[string]any{"allowed_categories": "编程, DevOps, AI"}},
	})
	if status != 200 {
		t.Fatalf("PUT settings = %d %#v", status, body)
	}
	postsPub := body["settings"].(map[string]any)["posts"].(map[string]any)
	if cats, _ := postsPub["allowed_categories"].([]any); len(cats) != 3 {
		t.Fatalf("public settings posts = %#v", postsPub)
	}

	// 保存非白名单 → 400 且不落盘
	status, body = doJSON(t, client, "POST", ts.URL+"/api/file/save", map[string]any{
		"path": "post/bad.md", "content": "正文",
		"frontmatter": map[string]any{"title": "bad", "draft": true, "categories": []string{"随笔"}},
	})
	if status != 400 || body["success"] != false || !strings.Contains(body["message"].(string), "随笔") {
		t.Fatalf("非法分类保存应 400: %d %#v", status, body)
	}
	if _, err := os.Stat(filepath.Join(contentDir, "post", "bad.md")); !os.IsNotExist(err) {
		t.Fatal("400 时文件不应写入磁盘")
	}

	// 已有非法分类的草稿：状态提示 + 发布 400 且 draft 不变
	status, body = doJSON(t, client, "GET", ts.URL+"/api/article/status?file_path=post/open.md", nil)
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	if errs, _ := body["status"].(map[string]any)["publish_errors"].([]any); len(errs) == 0 {
		t.Fatalf("publish_errors 应提示分类问题: %#v", body["status"])
	}
	status, body = doJSON(t, client, "POST", ts.URL+"/api/article/publish", map[string]any{"file_path": "post/open.md"})
	if status != 400 || !strings.Contains(body["error"].(string), "随笔") {
		t.Fatalf("非法分类发布应 400: %d %#v", status, body)
	}
	diskBytes, err := os.ReadFile(filepath.Join(contentDir, "post/open.md"))
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	if !strings.Contains(disk, "draft: true") {
		t.Fatalf("发布被拒后磁盘 draft 不应改变: %s", disk)
	}

	// 合法分类保存并发布 → 200
	status, _ = doJSON(t, client, "POST", ts.URL+"/api/file/save", map[string]any{
		"path": "post/good.md", "content": "正文",
		"frontmatter": map[string]any{"title": "good", "draft": true, "categories": []string{"DevOps", "AI"}},
	})
	if status != 200 {
		t.Fatalf("合法保存 status = %d", status)
	}
	status, body = doJSON(t, client, "POST", ts.URL+"/api/article/publish", map[string]any{"file_path": "post/good.md"})
	if status != 200 || body["success"] != true {
		t.Fatalf("合法发布应成功: %d %#v", status, body)
	}

	// AI 生成：prompt 含白名单且输出剔除随笔、归一 DevOps 拼写
	status, body = doJSON(t, client, "POST", ts.URL+"/api/frontmatter/generate",
		map[string]any{"content": "这是一篇用于测试分类白名单拦截的文章内容，长度足够。"})
	if status != 200 {
		t.Fatalf("fm generate = %d %#v", status, body)
	}
	fmCats, _ := body["frontmatter"].(map[string]any)["categories"].([]any)
	if len(fmCats) != 1 || fmCats[0] != "AI" {
		t.Fatalf("AI 分类应过滤为白名单内项: %#v", body["frontmatter"])
	}

	// 导入外部 md：非法分类被剔除并告警，导入仍成功
	importBody := "---\ntitle: 导入文章\ncategories:\n  - 随笔\n  - 编程\n---\n\n导入正文\n"
	status, body = doJSON(t, client, "POST", ts.URL+"/api/article/import", map[string]any{
		"filename": "imported.md", "content": importBody,
	})
	if status != 200 || body["success"] != true {
		t.Fatalf("导入应成功: %d %#v", status, body)
	}
	warnings := body["warnings"].([]any)
	foundWarn := false
	for _, w := range warnings {
		if s, ok := w.(string); ok && strings.Contains(s, "随笔") {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("warnings 应提示忽略的分类: %#v", warnings)
	}
	importedBytes, err := os.ReadFile(filepath.Join(contentDir, body["path"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	importedRaw := string(importedBytes)
	if strings.Contains(importedRaw, "随笔") || !strings.Contains(importedRaw, "编程") {
		t.Fatalf("导入文件分类清洗不符: %s", importedRaw)
	}
}
