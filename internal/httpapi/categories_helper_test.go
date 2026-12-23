package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sun-praise/hugo-admin/v3/internal/settings"
)

// splitEnvCategories 与设置页共用同一套逗号（含中文逗号）分隔规则。
func TestSplitEnvCategories(t *testing.T) {
	got := splitEnvCategories(" 编程， DevOps,编程\n\n AI ")
	if strings.Join(got, ",") != "编程,DevOps,编程,AI" {
		t.Fatalf("split = %#v", got)
	}
	if got := splitEnvCategories("  "); len(got) != 0 {
		t.Fatalf("空输入 = %#v", got)
	}
}

// 未注入 settings 服务时回退环境变量 ALLOWED_CATEGORIES，拦截同样生效。
func TestAllowedCategoriesEnvFallback(t *testing.T) {
	t.Setenv("ALLOWED_CATEGORIES", "编程, DevOps")
	ts := newTestServerOpts(t, t.TempDir(), Options{})
	client := ts.Client()
	login(t, client, ts.URL)

	status, body := doJSON(t, client, "POST", ts.URL+"/api/file/save", map[string]any{
		"path": "post/env.md", "content": "正文",
		"frontmatter": map[string]any{"title": "env", "draft": true, "categories": []string{"随笔"}},
	})
	if status != 400 || !strings.Contains(body["message"].(string), "随笔") {
		t.Fatalf("环境变量白名单应拦截: %d %#v", status, body)
	}
	status, _ = doJSON(t, client, "POST", ts.URL+"/api/file/save", map[string]any{
		"path": "post/env.md", "content": "正文",
		"frontmatter": map[string]any{"title": "env", "draft": true, "categories": []string{"DevOps"}},
	})
	if status != 200 {
		t.Fatalf("白名单内分类应放行: %d", status)
	}
}

// 设置服务存在但读取出错（文件损坏）时不 panic，按不限制处理。
func TestAllowedCategoriesSettingsErrorIsSafe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 绕过 NewService 的首次规范化写盘，保留损坏文件
	svc := settings.NewService(path, nil, "")
	_ = svc
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	ts := newTestServerOpts(t, dir, Options{Settings: svc})
	client := ts.Client()
	login(t, client, ts.URL)
	status, body := doJSON(t, client, "POST", ts.URL+"/api/file/save", map[string]any{
		"path": "post/x.md", "content": "正文",
		"frontmatter": map[string]any{"title": "x", "categories": []string{"随笔"}},
	})
	if status != 200 {
		t.Fatalf("设置读取失败时不应拦截: %d %#v", status, body)
	}
}
