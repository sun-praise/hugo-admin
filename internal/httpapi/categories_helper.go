package httpapi

import (
	"os"
	"strings"

	"github.com/sun-praise/hugo-admin/v3/internal/posts"
)

// allowedCategories 返回当前生效的文章分类白名单（每次从设置读取，
// 设置页保存后立即生效；settingsSvc 缺失时回退环境变量）。空切片 = 不限制。
func (s *Server) allowedCategories() []string {
	if s.settingsSvc != nil {
		if st, err := s.settingsSvc.GetSettings(); err == nil && st != nil {
			return posts.CleanCategoryWhitelist(posts.CategoryList(st.Posts["allowed_categories"]))
		}
	}
	return posts.CleanCategoryWhitelist(splitEnvCategories(os.Getenv("ALLOWED_CATEGORIES")))
}

func splitEnvCategories(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' || r == '\n' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
