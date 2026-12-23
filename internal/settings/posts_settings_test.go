package settings

import (
	"os"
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

func TestAllowedCategoriesInvalidValues(t *testing.T) {
	// UpdateSettings：类型非法报 ValidationError
	s := NewService(filepath.Join(t.TempDir(), "settings.json"), nil, "")
	if _, err := s.UpdateSettings(map[string]any{
		"posts": map[string]any{"allowed_categories": 42},
	}); err == nil {
		t.Fatal("非数组/字符串类型应报错")
	}

	// 手改文件里的非法值：加载时静默归一为空（不限制），不让整个设置读取失败
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"posts":{"allowed_categories":{"bad":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := NewService(path, nil, "").GetSettings()
	if err != nil {
		t.Fatalf("非法值不应导致读取失败: %v", err)
	}
	if cats, ok := st.Posts["allowed_categories"].([]string); !ok || len(cats) != 0 {
		t.Fatalf("非法值应归一为空数组: %#v", st.Posts["allowed_categories"])
	}

	// 文件里显式 null 同样视为空
	if err := os.WriteFile(path, []byte(`{"posts":{"allowed_categories":null}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err = NewService(path, nil, "").GetSettings()
	if err != nil || len(st.Posts["allowed_categories"].([]string)) != 0 {
		t.Fatalf("null 应视为空: %#v %v", st.Posts, err)
	}
}
