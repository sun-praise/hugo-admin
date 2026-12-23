package posts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveFileCategoryWhitelist(t *testing.T) {
	contentDir := t.TempDir()
	allowed := []string{"编程", "DevOps", "AI"}

	// 非白名单：拒绝且不落盘
	ok, msg, _ := SaveFile(contentDir, "post/bad/index.md", "正文",
		map[string]any{"title": "x", "categories": []any{"随笔"}}, nil, allowed...)
	if ok {
		t.Fatal("非白名单分类应保存失败")
	}
	catErr, isCat := msg.(*InvalidCategoriesError)
	if !isCat || !strings.Contains(catErr.Error(), "随笔") {
		t.Fatalf("错误形态不符: %#v", msg)
	}
	if _, err := os.Stat(filepath.Join(contentDir, "post", "bad")); !os.IsNotExist(err) {
		t.Fatal("校验失败不应创建文章目录或文件")
	}

	// 大小写不一致：保存层精确匹配拒绝
	ok, _, _ = SaveFile(contentDir, "post/case/index.md", "正文",
		map[string]any{"categories": []any{"devops"}}, nil, allowed...)
	if ok {
		t.Fatal("大小写不一致应按博客 CI 规则拒绝")
	}

	// 合法分类正常写入
	ok, _, _ = SaveFile(contentDir, "post/ok/index.md", "正文",
		map[string]any{"title": "ok", "categories": []string{"编程", "AI"}}, nil, allowed...)
	if !ok {
		t.Fatal("合法分类应保存成功")
	}

	// fmData 为空时校验原文 frontmatter
	ok, _, _ = SaveFile(contentDir, "post/raw/index.md", "---\ntitle: raw\ncategories: [随笔]\n---\n正文\n", nil, nil, allowed...)
	if ok {
		t.Fatal("原文 frontmatter 含非白名单分类也应拒绝")
	}

	// 非 post 目录（如 pages）不限制
	ok, _, _ = SaveFile(contentDir, "pages/about.md", "正文",
		map[string]any{"title": "about", "categories": []any{"随笔"}}, nil, allowed...)
	if !ok {
		t.Fatal("非 post 目录不应受分类白名单限制")
	}

	// 空白名单不限制
	ok, _, _ = SaveFile(contentDir, "post/any/index.md", "正文",
		map[string]any{"title": "any", "categories": []any{"随笔"}}, nil)
	if !ok {
		t.Fatal("未传白名单应保持原行为")
	}
}

func TestPublishCategoryWhitelist(t *testing.T) {
	contentDir := t.TempDir()
	allowed := []string{"编程", "AI"}
	rel := "post/draft-cat/index.md"
	if ok, _, _ := SaveFile(contentDir, rel, "正文",
		map[string]any{"title": "草稿", "draft": true, "categories": []any{"随笔"}}, nil); !ok {
		t.Fatal("预置草稿失败")
	}

	ok, msg, _ := PublishArticle(contentDir, rel, allowed...)
	if ok || !strings.Contains(msg, "随笔") || !strings.Contains(msg, "编程") {
		t.Fatalf("非法分类发布应被拒并提示可选分类: %v %s", ok, msg)
	}
	if _, _, fm, _ := ReadFileWithFrontmatter(contentDir, rel); fm["draft"] != true {
		t.Fatalf("发布失败后 draft 应仍为 true: %#v", fm)
	}

	status := GetPublishStatus(contentDir, rel, allowed...)
	errs, _ := status["publish_errors"].([]string)
	if len(errs) != 1 || !strings.Contains(errs[0], "随笔") {
		t.Fatalf("publish_errors 应包含分类提示: %#v", status["publish_errors"])
	}

	bulk := BulkPublishArticles(contentDir, []string{rel}, allowed...)
	if bulk["published_count"].(int) != 0 || bulk["failed_count"].(int) != 1 {
		t.Fatalf("批量发布统计不符: %#v", bulk)
	}

	// 改成合法分类后发布成功
	ok, content, _, _ := ReadFileWithFrontmatter(contentDir, rel)
	_ = content
	_, body, fm, _ := ReadFileWithFrontmatter(contentDir, rel)
	fm["categories"] = []any{"AI"}
	if ok, _, _ := SaveFile(contentDir, rel, body, fm, nil, allowed...); !ok {
		t.Fatal("改为合法分类保存应成功")
	}
	if ok, msg, _ := PublishArticle(contentDir, rel, allowed...); !ok {
		t.Fatalf("合法分类发布应成功: %s", msg)
	}
}

func TestFilterCategoriesCanonical(t *testing.T) {
	allowed := []string{"编程", "DevOps", "AI"}
	kept, dropped := FilterCategoriesCanonical([]string{"devops", "随笔", "AI", "DEVOPS"}, allowed)
	if strings.Join(kept, ",") != "DevOps,AI" || strings.Join(dropped, ",") != "随笔" {
		t.Fatalf("kept=%v dropped=%v", kept, dropped)
	}
}

func TestCategoryListVariants(t *testing.T) {
	if got := CategoryList(" AI "); len(got) != 1 || got[0] != "AI" {
		t.Fatalf("string 形态 = %v", got)
	}
	if got := CategoryList("   "); got != nil {
		t.Fatalf("空白 string 应为 nil: %v", got)
	}
	if got := CategoryList(42); got != nil {
		t.Fatalf("不支持的类型应为 nil: %v", got)
	}
	if got := CategoryList([]any{" a ", 1, "", "b"}); strings.Join(got, ",") != "a,b" {
		t.Fatalf("[]any = %v", got)
	}
}

func TestCleanCategoryWhitelist(t *testing.T) {
	if got := CleanCategoryWhitelist(nil); got != nil {
		t.Fatalf("空输入应为 nil: %v", got)
	}
	if got := CleanCategoryWhitelist([]string{" ", "AI", "AI", " DevOps "}); strings.Join(got, ",") != "AI,DevOps" {
		t.Fatalf("去空白去重 = %v", got)
	}
}

func TestValidateCategoriesNoop(t *testing.T) {
	if got := ValidateCategories([]string{"随笔"}, nil); got != nil {
		t.Fatalf("空白名单不应校验: %v", got)
	}
	if got := ValidateCategories(nil, []string{"AI"}); got != nil {
		t.Fatalf("无分类不应校验: %v", got)
	}
}

func TestFilterCategoriesCanonicalEdgeCases(t *testing.T) {
	allowed := []string{"AI"}
	cats := []string{"随笔"}
	if kept, dropped := FilterCategoriesCanonical(cats, nil); len(kept) != 1 || dropped != nil {
		t.Fatalf("空白名单应原样返回: %v %v", kept, dropped)
	}
	kept, dropped := FilterCategoriesCanonical([]string{"", "  ", "随笔", "随笔", "ai"}, allowed)
	if strings.Join(kept, ",") != "AI" || strings.Join(dropped, ",") != "随笔" {
		t.Fatalf("空白跳过、dropped 去重: kept=%v dropped=%v", kept, dropped)
	}
}
