package posts

import (
	"fmt"
	"path/filepath"
	"strings"
)

// InvalidCategoriesError 表示文章 frontmatter 含有白名单外的分类。
// SaveFile 将其作为失败原因（any）返回，调用方据此映射 HTTP 400。
type InvalidCategoriesError struct {
	Invalid []string
	Allowed []string
}

func (e *InvalidCategoriesError) Error() string {
	return fmt.Sprintf("分类 %s 不在允许列表中（大小写需一致；可选分类: %s）",
		strings.Join(e.Invalid, ", "), strings.Join(e.Allowed, ", "))
}

// CategoryList 把 frontmatter 中的 categories（[]any / []string / 单个 string）
// 统一提取为非空字符串切片。
func CategoryList(v any) []string {
	switch t := v.(type) {
	case string:
		if s := strings.TrimSpace(t); s != "" {
			return []string{s}
		}
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	}
	return nil
}

// CleanCategoryWhitelist 去空白、去重（保持原顺序），空列表表示不限制。
func CleanCategoryWhitelist(allowed []string) []string {
	if len(allowed) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(allowed))
	out := make([]string, 0, len(allowed))
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return out
}

// ValidateCategories 精确匹配（与博客 check_categories.py 一致），
// 返回不在白名单中的分类；allowed 为空时不限制。
func ValidateCategories(cats, allowed []string) []string {
	allowed = CleanCategoryWhitelist(allowed)
	if len(allowed) == 0 || len(cats) == 0 {
		return nil
	}
	set := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		set[a] = true
	}
	var invalid []string
	seen := map[string]bool{}
	for _, c := range cats {
		if !set[c] && !seen[c] {
			seen[c] = true
			invalid = append(invalid, c)
		}
	}
	return invalid
}

// FilterCategoriesCanonical 过滤白名单内分类：大小写不敏感匹配并归一化为
// 白名单标准拼写，去重；allowed 为空时原样返回。用于 AI 输出与导入清洗。
func FilterCategoriesCanonical(cats, allowed []string) (kept, dropped []string) {
	allowed = CleanCategoryWhitelist(allowed)
	if len(allowed) == 0 {
		return cats, nil
	}
	seen := map[string]bool{}
	for _, c := range cats {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		canonical, ok := MatchCanonicalCategory(c, allowed)
		if !ok {
			if !contains(dropped, c) {
				dropped = append(dropped, c)
			}
			continue
		}
		if !seen[canonical] {
			seen[canonical] = true
			kept = append(kept, canonical)
		}
	}
	return kept, dropped
}

// MatchCanonicalCategory 先精确匹配，再大小写不敏感匹配，返回白名单中的标准写法。
func MatchCanonicalCategory(c string, allowed []string) (string, bool) {
	for _, a := range allowed {
		if a == c {
			return a, true
		}
	}
	for _, a := range allowed {
		if strings.EqualFold(a, c) {
			return a, true
		}
	}
	return "", false
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// isPostFile 判断目标文件是否位于 content/post 下（与博客 CI 校验目录一致）。
func isPostFile(contentDir, absPath string) bool {
	rel, err := filepath.Rel(resolvePath(contentDir), resolvePath(absPath))
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	return len(parts) >= 2 && parts[0] == "post"
}
