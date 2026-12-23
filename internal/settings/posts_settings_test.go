package settings

import (
	"path/filepath"
	"testing"
)

func TestAllowedCategoriesSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := NewService(path, map[string]string{"ALLOWED_CATEGORIES": "编程, DevOps,编程"}, "")

	st, err := s.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	cats, _ := st.Posts["allowed_categories"].([]string)
	if len(cats) != 2 || cats[0] != "编程" || cats[1] != "DevOps" {
		t.Fatalf("默认白名单 = %#v", st.Posts["allowed_categories"])
	}
	pub := s.ToPublicSettings(st)
	if cats, _ := pub["posts"].(map[string]any)["allowed_categories"].([]string); len(cats) != 2 {
		t.Fatalf("public posts = %#v", pub["posts"])
	}

	// 字符串形式（含中文逗号）更新 + 去重
	st, err = s.UpdateSettings(map[string]any{
		"posts": map[string]any{"allowed_categories": "AI，生活, AI"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cats, _ := st.Posts["allowed_categories"].([]string); len(cats) != 2 || cats[0] != "AI" || cats[1] != "生活" {
		t.Fatalf("更新后白名单 = %#v", st.Posts["allowed_categories"])
	}

	// 落盘重读仍生效；清空恢复不限制
	reopened := NewService(path, nil, "")
	st, err = reopened.GetSettings()
	if err != nil || len(st.Posts["allowed_categories"].([]string)) != 2 {
		t.Fatalf("重读白名单 = %#v, err = %v", st, err)
	}
	st, err = reopened.UpdateSettings(map[string]any{
		"posts": map[string]any{"allowed_categories": []any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cats, ok := st.Posts["allowed_categories"].([]string); !ok || len(cats) != 0 {
		t.Fatalf("清空应为非 nil 空数组: %#v", st.Posts["allowed_categories"])
	}

	// 非字符串项报 ValidationError
	if _, err := s.UpdateSettings(map[string]any{
		"posts": map[string]any{"allowed_categories": []any{42}},
	}); err == nil {
		t.Fatal("非字符串分类应报错")
	}
}
