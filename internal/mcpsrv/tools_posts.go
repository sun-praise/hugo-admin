package mcpsrv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sun-praise/hugo-admin/v3/internal/posts"
)

const (
	defaultSearchPerPage = 10
	maxSearchPerPage     = 50

	// maxPostBytes 限制 read_post 返回的文件大小，避免把超大文件灌进模型上下文。
	maxPostBytes = 1 << 20
)

// textExts 是 read_post 接受的文本类扩展名。图片等二进制文件读出来对模型
// 没有意义，只会占用上下文。
var textExts = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".yaml": true, ".yml": true,
	".toml": true, ".json": true,
}

type searchPostsIn struct {
	Query    string `json:"query,omitempty" jsonschema:"搜索关键词，匹配标题、描述、正文、标签、分类；留空则按日期列出全部文章"`
	Tag      string `json:"tag,omitempty" jsonschema:"按标签过滤"`
	Category string `json:"category,omitempty" jsonschema:"按分类过滤"`
	Page     int    `json:"page,omitzero" jsonschema:"页码，从 1 开始，默认 1"`
	PerPage  int    `json:"per_page,omitzero" jsonschema:"每页条数，默认 10，最大 50"`
}

type postSummary struct {
	Title       string   `json:"title"`
	Path        string   `json:"path"`               // 相对 content 目录，给 read_post
	GitPath     string   `json:"git_path,omitempty"` // 相对仓库根，给 git_diff / git_commit
	Date        string   `json:"date,omitempty"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags"`
	Categories  []string `json:"categories"`
}

type searchPostsOut struct {
	Total      int           `json:"total"`
	Page       int           `json:"page"`
	PerPage    int           `json:"per_page"`
	TotalPages int           `json:"total_pages"`
	HasNext    bool          `json:"has_next"`
	Posts      []postSummary `json:"posts"`
}

func (s *Server) searchPosts(_ context.Context, _ *mcp.CallToolRequest, in searchPostsIn) (*mcp.CallToolResult, searchPostsOut, error) {
	page := max(in.Page, 1)
	perPage := min(max(cmp.Or(in.PerPage, defaultSearchPerPage), 1), maxSearchPerPage)
	res := posts.GetPosts(s.deps.ContentDir, in.Query, in.Category, in.Tag, page, perPage)
	out := searchPostsOut{
		Total: res.Total, Page: res.Page, PerPage: res.PerPage,
		TotalPages: res.TotalPages, HasNext: res.HasNext,
		Posts: make([]postSummary, 0, len(res.Posts)),
	}
	for _, p := range res.Posts {
		out.Posts = append(out.Posts, postSummary{
			Title: p.Title, Path: p.Path, GitPath: s.gitPath(p.Path), Date: p.Date,
			Description: p.Description, Tags: p.Tags, Categories: p.Categories,
		})
	}
	return nil, out, nil
}

type readPostIn struct {
	Path string `json:"path" jsonschema:"相对 content 目录的文件路径，如 post/hello/index.md；可从 search_posts 的结果获得"`
}

type readPostOut struct {
	Path        string         `json:"path"`
	GitPath     string         `json:"git_path,omitempty"`
	Frontmatter map[string]any `json:"frontmatter"`
	Content     string         `json:"content"`
	MTime       float64        `json:"mtime"`
	ModifiedAt  string         `json:"modified_at,omitempty"`
}

func (s *Server) readPost(_ context.Context, _ *mcp.CallToolRequest, in readPostIn) (*mcp.CallToolResult, readPostOut, error) {
	rel, err := s.postPath(in.Path)
	if err != nil {
		return nil, readPostOut{}, err
	}
	ok, body, meta, mtime := posts.ReadFileWithFrontmatter(s.deps.ContentDir, rel)
	if !ok {
		// posts 的错误文本带绝对路径，这里换成相对路径的说法，不往外泄目录结构
		if _, statErr := os.Stat(filepath.Join(s.deps.ContentDir, filepath.FromSlash(rel))); errors.Is(statErr, fs.ErrNotExist) {
			return nil, readPostOut{}, fmt.Errorf("文件不存在: %s", rel)
		}
		return nil, readPostOut{}, fmt.Errorf("无法读取 %s：不是常规文件，或不在允许的目录中", rel)
	}
	if len(body) > maxPostBytes {
		return nil, readPostOut{}, fmt.Errorf("文件过大（%d 字节），read_post 最多读取 %d 字节", len(body), maxPostBytes)
	}
	if meta == nil {
		meta = map[string]any{}
	}
	return nil, readPostOut{
		Path:        rel,
		GitPath:     s.gitPath(rel),
		Frontmatter: meta,
		Content:     body,
		MTime:       mtime,
		ModifiedAt:  time.Unix(int64(mtime), 0).Format(time.DateTime),
	}, nil
}

type createPostIn struct {
	Title string `json:"title" jsonschema:"文章标题；用来生成目录名（日期-slug）并写入 frontmatter 的 title"`
}

type createPostOut struct {
	Path    string `json:"path"`
	GitPath string `json:"git_path,omitempty"`
	Message string `json:"message"`
}

func (s *Server) createPost(_ context.Context, _ *mcp.CallToolRequest, in createPostIn) (*mcp.CallToolResult, createPostOut, error) {
	title := strings.TrimSpace(in.Title)
	switch {
	case title == "":
		return nil, createPostOut{}, errors.New("title 不能为空")
	case strings.ContainsAny(title, "\r\n"):
		return nil, createPostOut{}, errors.New("title 不能包含换行")
	}
	ok, result := posts.CreatePost(s.deps.ContentDir, title)
	if !ok {
		if strings.HasPrefix(result, posts.ErrPostExists) {
			return nil, createPostOut{}, fmt.Errorf("%s；请换一个标题，或用 save_post 编辑现有文章", s.cleanError(result))
		}
		return nil, createPostOut{}, errors.New(s.cleanError(result))
	}
	return nil, createPostOut{Path: result, GitPath: s.gitPath(result), Message: "文章创建成功"}, nil
}

type savePostIn struct {
	Path          string         `json:"path" jsonschema:"相对 content 目录的文件路径，如 post/hello/index.md；文件不存在时会新建，父目录自动创建"`
	Content       string         `json:"content" jsonschema:"正文 Markdown（frontmatter 之外的部分）"`
	Frontmatter   map[string]any `json:"frontmatter,omitempty" jsonschema:"要写入的 frontmatter 字段（title、date、draft、tags、categories 等）；留空则把 content 原样写入，不生成 frontmatter 块"`
	ExpectedMtime *float64       `json:"expected_mtime,omitzero" jsonschema:"可选：上次 read_post / save_post 返回的 mtime；与磁盘不一致说明文件已被改动，会报错而不覆盖。force=true 时忽略"`
	Force         bool           `json:"force,omitzero" jsonschema:"true 强制保存，忽略 expected_mtime 乐观锁"`
}

type savePostOut struct {
	Path    string  `json:"path"`
	GitPath string  `json:"git_path,omitempty"`
	MTime   float64 `json:"mtime"`
	Message string  `json:"message"`
}

func (s *Server) savePost(_ context.Context, _ *mcp.CallToolRequest, in savePostIn) (*mcp.CallToolResult, savePostOut, error) {
	rel, err := s.postPath(in.Path)
	if err != nil {
		return nil, savePostOut{}, err
	}
	if in.Frontmatter == nil {
		// read_post 返回的 content 不含 frontmatter；未显式传 frontmatter 时
		// SaveFile 会整文件覆盖，把 title/date/tags/draft 全抹掉（草稿会变
		// 成非草稿）。已有 frontmatter 的文章必须显式传入，或传 {} 明确清空。
		if ok, _, existing, _ := posts.ReadFileWithFrontmatter(s.deps.ContentDir, rel); ok && len(existing) > 0 {
			return nil, savePostOut{}, fmt.Errorf(
				"目标文章已有 frontmatter（%s），未传 frontmatter 会把它整块抹掉：请把 read_post 返回的 frontmatter 一并传入后再保存，或传 frontmatter: {} 显式清空",
				strings.Join(slices.Sorted(maps.Keys(existing)), "、"))
		}
	}
	var expected *float64
	if !in.Force {
		expected = in.ExpectedMtime
	}
	var allowed []string
	if s.deps.AllowedCategories != nil {
		allowed = s.deps.AllowedCategories()
	}
	ok, message, mtime := posts.SaveFile(s.deps.ContentDir, rel, in.Content, in.Frontmatter, expected, allowed...)
	if !ok {
		if conflict, isConflict := message.(posts.ConflictInfo); isConflict {
			return nil, savePostOut{}, fmt.Errorf("%s：请先用 read_post 读取最新内容再重试，或向用户确认后传 force=true 强制覆盖",
				conflict.Message)
		}
		return nil, savePostOut{}, errors.New(s.cleanError(fmt.Sprint(message)))
	}
	msg, _ := message.(string)
	return nil, savePostOut{Path: rel, GitPath: s.gitPath(rel), MTime: mtime, Message: msg}, nil
}

// cleanError 把 posts 的失败文本里出现的 content 绝对路径换掉，不向调用方
// 泄露服务器目录结构。
func (s *Server) cleanError(msg string) string {
	if s.deps.ContentDir == "" {
		return msg
	}
	return strings.ReplaceAll(msg, s.deps.ContentDir, "content")
}

// gitPath 把相对 content 目录的路径换成相对仓库根的路径（git_* 工具的
// paths 要这个形式，如 content/post/hello/index.md）；内容目录不在仓库根
// 之下（或没配置仓库根）时返回空串，字段随 omitempty 省略。
func (s *Server) gitPath(contentRel string) string {
	if s.deps.RepoRoot == "" || s.deps.ContentDir == "" {
		return ""
	}
	rel, err := filepath.Rel(s.deps.RepoRoot, filepath.Join(s.deps.ContentDir, filepath.FromSlash(contentRel)))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

// postPath 校验文章工具的 path：必须是 content 目录内的相对路径，且是
// 文本类文件。返回以 / 分隔的规范相对路径。
func (s *Server) postPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	switch {
	case p == "":
		return "", errors.New("path 不能为空")
	case filepath.IsAbs(p):
		return "", errors.New("path 必须是相对 content 目录的路径")
	}
	rel := filepath.Clean(p)
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path 越界，必须位于 content 目录内")
	}
	rel = filepath.ToSlash(rel)
	if !textExts[strings.ToLower(filepath.Ext(rel))] {
		return "", fmt.Errorf("只支持文本文件（%s），不支持 %s",
			strings.Join(slices.Sorted(maps.Keys(textExts)), " "), filepath.Ext(rel))
	}
	return rel, nil
}
