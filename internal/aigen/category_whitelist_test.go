package aigen

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSanitizeFrontmatterWithWhitelist(t *testing.T) {
	allowed := []string{"编程", "DevOps", "AI"}
	out := SanitizeFrontmatter(map[string]any{
		"categories": []any{"随笔", "devops", "DEVOPS", "AI"},
	}, allowed...)
	cats, _ := out["categories"].([]string)
	if strings.Join(cats, ",") != "DevOps,AI" {
		t.Fatalf("categories = %#v", cats)
	}

	// 全部被过滤时不输出 categories 键
	out = SanitizeFrontmatter(map[string]any{
		"description": "摘要",
		"categories":  []any{"随笔"},
	}, allowed...)
	if _, exists := out["categories"]; exists {
		t.Fatalf("全被过滤不应输出 categories: %#v", out)
	}

	// 空数组传入视为不限制（与 nil 一致）
	out = SanitizeFrontmatter(map[string]any{"categories": []any{"随笔"}}, []string{}...)
	if cats, _ := out["categories"].([]string); len(cats) != 1 || cats[0] != "随笔" {
		t.Fatalf("空切片白名单不应过滤: %#v", out)
	}
}

func TestGenerateFrontmatterWhitelistPromptAndCache(t *testing.T) {
	resetFMCache(t)
	var calls atomic.Int32
	var lastPrompt atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		payload := string(body)
		lastPrompt.Store(payload)
		calls.Add(1)
		// 故意返回列表外分类与大小写不规范的分类
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"description\":\"d\",\"categories\":[\"devops\",\"随笔\"]}"}}]}`)
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	allowedA := []string{"编程", "DevOps", "AI"}
	ok, res := GenerateFrontmatter("同一篇文章用于白名单缓存隔离测试", "test-key", srv.URL, "m", now, allowedA...)
	if !ok {
		t.Fatalf("生成失败: %v", res)
	}
	fm := res.(map[string]any)
	if cats, _ := fm["categories"].([]string); strings.Join(cats, ",") != "DevOps" {
		t.Fatalf("categories 应归一为白名单拼写并剔除随笔: %#v", fm)
	}
	if got := lastPrompt.Load().(string); !strings.Contains(got, "DevOps") || !strings.Contains(got, "不得创造") {
		t.Fatalf("prompt 应包含白名单约束: %s", got)
	}

	// 相同正文换一份白名单：不能命中旧缓存，且输出按新白名单过滤
	allowedB := []string{"生活"}
	ok, res = GenerateFrontmatter("同一篇文章用于白名单缓存隔离测试", "test-key", srv.URL, "m", now.Add(time.Minute), allowedB...)
	if !ok {
		t.Fatalf("第二次生成失败: %v", res)
	}
	if calls.Load() != 2 {
		t.Fatalf("白名单不同不应命中缓存，calls = %d", calls.Load())
	}
	if _, exists := res.(map[string]any)["categories"]; exists {
		t.Fatalf("新白名单下无合法分类，不应沿用旧 categories: %#v", res)
	}
}

func TestSanitizeFrontmatterWhitelistEdgeCases(t *testing.T) {
	// 空白项跳过；[]string 形态也接受
	out := SanitizeFrontmatter(map[string]any{
		"tags":       []string{" a ", ""},
		"categories": []string{" ", "AI", " "},
	}, []string{"AI"}...)
	if tags := out["tags"].([]string); len(tags) != 1 || tags[0] != "a" {
		t.Fatalf("tags = %#v", out["tags"])
	}
	if cats := out["categories"].([]string); len(cats) != 1 || cats[0] != "AI" {
		t.Fatalf("categories = %#v", out["categories"])
	}

	// 白名单含空白/重复项时先清洗再匹配
	out = SanitizeFrontmatter(map[string]any{"categories": []any{" AI "}},
		" ", "AI", "AI")
	if cats := out["categories"].([]string); len(cats) != 1 || cats[0] != "AI" {
		t.Fatalf("categories = %#v", out["categories"])
	}
}
