package posts

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/sun-praise/hugo-admin/v3/internal/frontmatter"
)

// 写域：对齐 services/post_service.py 的 read_file /
// read_file_with_frontmatter / save_file / create_post。

// ConflictInfo 是 save 乐观锁冲突时的负载（HTTP 409）。
type ConflictInfo struct {
	Conflict       bool    `json:"conflict"`
	CurrentContent string  `json:"current_content"`
	CurrentMTime   float64 `json:"current_mtime"`
	Message        string  `json:"message"`
}

// resolvePath 近似 Python Path.resolve()（非 strict）：解析存在的部分的
// 符号链接，不存在的尾段保留。
func resolvePath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	parent := filepath.Dir(abs)
	if resolvedParent, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Join(resolvedParent, filepath.Base(abs))
	}
	return filepath.Clean(abs)
}

// isSafePath 判断解析后的路径位于 content 目录下（含自身）。
func isSafePath(contentDir, p string) bool {
	if !filepath.IsAbs(p) {
		p = filepath.Join(contentDir, p)
	}
	rp, rc := resolvePath(p), resolvePath(contentDir)
	return rp == rc || strings.HasPrefix(rp, rc+string(filepath.Separator))
}

// joinContent 相对路径拼到 content 目录下，绝对路径原样返回。
func joinContent(contentDir, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(contentDir, p)
}

func fileMTime(path string) (float64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return float64(st.ModTime().UnixNano()) / 1e9, nil
}

// ReadFile 对齐 read_file：返回 (ok, 内容或错误消息, mtime)。
func ReadFile(contentDir, filePath string) (bool, string, float64) {
	abs := joinContent(contentDir, filePath)
	if !isSafePath(contentDir, abs) {
		return false, "访问被拒绝:文件不在允许的目录中", 0
	}
	data, err := os.ReadFile(abs)
	if os.IsNotExist(err) {
		return false, fmt.Sprintf("文件不存在: %s", abs), 0
	}
	if err != nil {
		return false, fmt.Sprintf("读取文件失败: %v", err), 0
	}
	mtime, err := fileMTime(abs)
	if err != nil {
		return false, fmt.Sprintf("读取文件失败: %v", err), 0
	}
	return true, string(data), mtime
}

// ReadFileWithFrontmatter 对齐 read_file_with_frontmatter：经
// frontmatter.Parse 切分（---/+++ 双格式），正文再剥重复 frontmatter。
func ReadFileWithFrontmatter(contentDir, filePath string) (bool, string, map[string]any, float64) {
	abs := joinContent(contentDir, filePath)
	if !isSafePath(contentDir, abs) {
		return false, "访问被拒绝:文件不在允许的目录中", map[string]any{}, 0
	}
	data, err := os.ReadFile(abs)
	if os.IsNotExist(err) {
		return false, fmt.Sprintf("文件不存在: %s", abs), map[string]any{}, 0
	}
	if err != nil {
		return false, fmt.Sprintf("读取文件失败: %v", err), map[string]any{}, 0
	}
	mtime, err := fileMTime(abs)
	if err != nil {
		return false, fmt.Sprintf("读取文件失败: %v", err), map[string]any{}, 0
	}

	metadata := map[string]any{}
	body := string(data)
	if doc, err := frontmatter.Parse(data); err == nil {
		metadata = doc.Metadata
		if doc.Degraded {
			// 降级文档原文即正文：不剥块，否则编辑保存一次会静默
			// 丢掉开头的 +++ 块
			body = doc.Content
		} else {
			// 双重 frontmatter 剥离（既有语义）。取舍：降级文档一旦带
			// fm 字段保存过，文件变为「合法 frontmatter + 正文残留 +++
			// 块」，此处按该既有语义剥除开头伪块（与非法 YAML 同款，
			// 见 TestSaveFileDegradedTOMLWithFM 的 read-after-save 断言）
			body = StripLeadingFrontmatter(doc.Content)
		}
	} else {
		// 非法 YAML frontmatter：回退空 dict，剥掉坏块（既有行为）
		metadata = map[string]any{}
		body = StripLeadingFrontmatter(string(data))
	}

	// normalized：非基础类型值转字符串（对齐 Python 实现）。
	// time.Time 转 RFC3339（parseDate 可直接再解析，等价 Python 的
	// str(datetime) "2006-01-02 15:04:05" 往返）；int64 是 go-toml 的
	// 整数类型，保留数值避免 weight = 5 被串化。递归处理嵌套 map 与
	// 数组（如 TOML 日期数组）
	normalized := make(map[string]any, len(metadata))
	for k, v := range metadata {
		normalized[k] = normalizeEditorValue(v)
	}
	return true, body, normalized, mtime
}

func normalizeEditorValue(v any) any {
	switch t := v.(type) {
	case string, int, int64, float64, bool, nil:
		return v
	case time.Time:
		return t.Format(time.RFC3339)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = normalizeEditorValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = normalizeEditorValue(val)
		}
		return out
	default:
		return fmt.Sprintf("%v", v)
	}
}

// SaveFile 对齐 save_file。expectedMtime 非 nil 时做乐观锁校验，
// 冲突返回 ConflictInfo（调用方映射为 HTTP 409）。allowedCategories 非空时
// 对 content/post 下文件校验分类白名单，非法返回 *InvalidCategoriesError（400）。
func SaveFile(contentDir, filePath, content string, fmData map[string]any, expectedMtime *float64, allowedCategories ...string) (bool, any, float64) {
	abs := joinContent(contentDir, filePath)
	if !isSafePath(contentDir, abs) {
		return false, "访问被拒绝:文件不在允许的目录中", 0
	}

	if expectedMtime != nil {
		if current, err := fileMTime(abs); err == nil {
			if diff := current - *expectedMtime; diff > 0.001 || diff < -0.001 {
				currentContent, _ := os.ReadFile(abs)
				return false, ConflictInfo{
					Conflict:       true,
					CurrentContent: string(currentContent),
					CurrentMTime:   current,
					Message:        "文件已被其他人修改",
				}, 0
			}
		}
	}

	allowed := CleanCategoryWhitelist(allowedCategories)
	if len(allowed) > 0 && isPostFile(contentDir, abs) {
		var cats []string
		if len(fmData) > 0 {
			cats = CategoryList(fmData["categories"])
		} else if doc, err := frontmatter.Parse([]byte(content)); err == nil && !doc.Degraded {
			cats = CategoryList(doc.Metadata["categories"])
		}
		if invalid := ValidateCategories(cats, allowed); len(invalid) > 0 {
			return false, &InvalidCategoriesError{Invalid: invalid, Allowed: allowed}, 0
		}
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return false, fmt.Sprintf("保存文件失败: %v", err), 0
	}

	var fileContent string
	if len(fmData) > 0 {
		doc := &frontmatter.Document{
			Metadata: fmData,
			Content:  StripLeadingFrontmatter(content),
		}
		if existing, err := os.ReadFile(abs); err == nil {
			if d, perr := frontmatter.Parse(existing); perr == nil && d.Degraded {
				// 磁盘是降级文档：content 即原文正文，不剥块，
				// 否则新增任一 fm 字段保存就会丢掉开头的 +++ 块
				doc.Content = content
			} else {
				// 覆盖已有 +++ 文件时保留 TOML 格式
				doc.TOML = hasTOMLLeading(string(existing))
			}
		} else if hasTOMLLeading(content) {
			// 新文件：按正文首行分隔线判断格式，避免 +++ 写成 ---
			doc.TOML = true
		}
		fileContent = string(doc.Dump())
	} else {
		fileContent = content
	}

	if err := os.WriteFile(abs, []byte(fileContent), 0o644); err != nil {
		return false, fmt.Sprintf("保存文件失败: %v", err), 0
	}
	newMtime, err := fileMTime(abs)
	if err != nil {
		return false, fmt.Sprintf("保存文件失败: %v", err), 0
	}
	return true, "文件保存成功", newMtime
}

// ErrPostExists 是 CreatePost 遇到同名文章时的错误消息前缀，
// 调用方（如 HTTP 路由）据此识别冲突。
const ErrPostExists = "同名文章已存在"

// CreatePost 对齐 create_post：slugify 标题、当日目录、手工构造
// frontmatter（东八区时间）、返回相对路径。目标 index.md 已存在时
// 用 O_EXCL 原子失败，不覆盖已有文章。
func CreatePost(contentDir, title string) (bool, string) {
	slug := SlugifyTitle(title)
	postName := time.Now().Format("2006-01-02") + "-" + slug

	postDir := filepath.Join(contentDir, "post", postName)
	if err := os.MkdirAll(postDir, 0o755); err != nil {
		return false, fmt.Sprintf("创建文章失败: %v", err)
	}
	if !isSafePath(contentDir, postDir) {
		os.Remove(postDir)
		return false, "创建文章失败: 生成的路径超出内容目录"
	}

	postFile := filepath.Join(postDir, "index.md")
	rel, err := filepath.Rel(contentDir, postFile)
	if err != nil {
		return false, fmt.Sprintf("创建文章失败: %v", err)
	}
	relSlash := filepath.ToSlash(rel)

	cst := time.FixedZone("CST", 8*3600)
	dateStr := time.Now().In(cst).Format("2006-01-02T15:04:05+08:00")
	// 标题经 YAML 编码，含 ": "、 "#"、引号或换行时也能生成合法 frontmatter
	titleYAML, err := yaml.Marshal(title)
	if err != nil {
		return false, fmt.Sprintf("创建文章失败: %v", err)
	}

	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: %s", titleYAML)
	fmt.Fprintf(&b, "date: %s\n", dateStr)
	b.WriteString("draft: true\n")
	b.WriteString("categories: []\n")
	b.WriteString("tags: []\n")
	b.WriteString("---\n\n")
	b.WriteString("在这里编写你的文章内容...\n")

	f, err := os.OpenFile(postFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, fmt.Sprintf("%s: %s", ErrPostExists, relSlash)
		}
		return false, fmt.Sprintf("创建文章失败: %v", err)
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		os.Remove(postFile)
		return false, fmt.Sprintf("创建文章失败: %v", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(postFile)
		return false, fmt.Sprintf("创建文章失败: %v", err)
	}
	return true, relSlash
}

var (
	reUnsafeSlug = regexp.MustCompile(`[^\p{L}\p{N}_\x{4e00}-\x{9fa5}-]`)
	reDashRuns   = regexp.MustCompile(`-+`)
)

// SlugifyTitle 对齐 _slugify_title：保留中英文/数字/下划线/连字符，
// 其余替换为连字符并合并，空结果回退 untitled。
func SlugifyTitle(title string) string {
	slug := reUnsafeSlug.ReplaceAllString(title, "-")
	slug = reDashRuns.ReplaceAllString(slug, "-")
	slug = strings.Trim(strings.TrimSpace(strings.Trim(slug, "-")), "-")
	if slug == "" {
		return "untitled"
	}
	return slug
}

// hasTOMLLeading 判断文本是否以 +++ frontmatter 开头（容忍 BOM 与
// 分隔线前的空白行）。
func hasTOMLLeading(content string) bool {
	s := strings.TrimPrefix(content, "\uFEFF")
	s = strings.TrimLeft(s, " \t\r\n")
	return strings.HasPrefix(s, "+++")
}

// StripLeadingFrontmatter 剥离正文开头的 frontmatter 块（--- 与 +++，
// 可多层），无块时仅去掉前导换行。
func StripLeadingFrontmatter(content string) string {
	if content == "" {
		return content
	}
	for {
		trimmed := strings.TrimLeft(content, " \t\r\n")
		delim := ""
		if strings.HasPrefix(trimmed, "---") {
			delim = "---"
		} else if strings.HasPrefix(trimmed, "+++") {
			delim = "+++"
		}
		if delim == "" {
			break
		}
		lines := strings.Split(content, "\n")
		first := -1
		for i, ln := range lines {
			if strings.TrimSpace(ln) == delim {
				first = i
				break
			}
		}
		if first < 0 {
			return content
		}
		closed := false
		for i := first + 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == delim {
				body := lines[i+1:]
				for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
					body = body[1:]
				}
				content = strings.Join(body, "\n")
				closed = true
				break
			}
		}
		if !closed {
			return content
		}
	}
	return strings.TrimLeft(content, "\r\n")
}
