package mcpsrv

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sun-praise/hugo-admin/v3/internal/git"
)

const (
	testServerName = "hugo-admin"
	testVersion    = "3.2.0-test"
)

// testEnv 是一轮工具测试所需的全部依赖：临时博客仓库（含一次初始提交）、
// 其中的 content 目录，以及挂好工具的 MCP 服务端。
type testEnv struct {
	repo string
	srv  *Server
}

func newTestEnv(t *testing.T) testEnv {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	repo := t.TempDir()
	env := testEnv{repo: repo}
	env.git(t, "init", "-b", "main")
	env.git(t, "config", "user.name", "测试")
	env.git(t, "config", "user.email", "test@test.local")
	env.write(t, "content/post/hello/index.md",
		"---\ntitle: Hello Hugo\ndate: 2026-01-02\ntags: [go, hugo]\n---\nhello world\n")
	env.write(t, "content/post/old/index.md",
		"---\ntitle: Old Post\ndate: 2025-05-01\ndraft: true\n---\nold\n")
	env.git(t, "add", "-A")
	env.git(t, "commit", "-m", "init: 初始化站点")
	env.srv = New(testServerName, testVersion, Deps{
		ContentDir: filepath.Join(repo, "content"),
		RepoRoot:   repo,
		Git:        newGitService(t, repo),
	})
	return env
}

func newGitService(t *testing.T, repo string) *git.Service {
	t.Helper()
	svc, err := git.New(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func (e testEnv) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = e.repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (e testEnv) write(t *testing.T, rel, content string) {
	t.Helper()
	path := filepath.Join(e.repo, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// connect 用 SDK 客户端经真实 HTTP（Streamable）连上服务端，完成 initialize。
func connect(t *testing.T, srv *Server) *mcp.ClientSession {
	t.Helper()
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/api/mcp",
		HTTPClient: ts.Client(),
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (*mcp.CallToolResult, error) {
	t.Helper()
	return cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
}

// mustCall 调用工具并把结构化结果解码进 out；工具报错（isError）即测试失败。
func mustCall(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	res, err := call(t, cs, name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: isError: %s", name, textOf(res))
	}
	// 客户端拿到的 structuredContent 已解码成 any，重新编码一次再落到具体类型
	sc := res.StructuredContent
	if sc == nil {
		t.Fatalf("%s: 没有 structuredContent", name)
	}
	data, err := json.Marshal(sc)
	if err != nil {
		t.Fatalf("%s: 编码 structuredContent: %v", name, err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("%s: 解码 structuredContent: %v", name, err)
	}
}

// mustFail 调用工具，断言它以 isError 结束且错误文本包含 want。
func mustFail(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, want string) string {
	t.Helper()
	res, err := call(t, cs, name, args)
	if err != nil {
		t.Fatalf("%s: 协议层错误（应为 isError 结果）: %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("%s: 期望 isError，得到 %s", name, textOf(res))
	}
	text := textOf(res)
	if !strings.Contains(text, want) {
		t.Fatalf("%s: 错误文本 = %q，应包含 %q", name, text, want)
	}
	return text
}

func textOf(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func TestInitializeAndFeatures(t *testing.T) {
	env := newTestEnv(t)
	cs := connect(t, env.srv)

	init := cs.InitializeResult()
	if init.ServerInfo.Name != testServerName || init.ServerInfo.Version != testVersion {
		t.Fatalf("serverInfo = %#v", init.ServerInfo)
	}
	if !strings.Contains(init.Instructions, "git_commit 只提交不推送") {
		t.Fatalf("instructions = %q", init.Instructions)
	}

	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"create_post", "git_commit", "git_diff", "git_log", "git_push", "git_status", "read_post", "save_post", "search_posts"}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}

	byName := map[string]*mcp.Tool{}
	for _, tl := range tools.Tools {
		byName[tl.Name] = tl
		if tl.Description == "" || tl.Title == "" {
			t.Errorf("%s: 缺少 title 或 description", tl.Name)
		}
		if tl.Annotations == nil {
			t.Errorf("%s: 缺少 annotations", tl.Name)
		}
	}
	// 参数必填性：只有 read_post.path、create_post.title、save_post.path/content
	// 与 git_commit.message 必填；其余工具的 schema 里不出现 required
	// （SDK 校验入参，多余字段也会被拒）
	for name, tl := range byName {
		schema, _ := tl.InputSchema.(map[string]any)
		switch name {
		case "read_post":
			if got := fmt.Sprint(schema["required"]); got != "[path]" {
				t.Errorf("read_post: required = %s", got)
			}
		case "create_post":
			if got := fmt.Sprint(schema["required"]); got != "[title]" {
				t.Errorf("create_post: required = %s", got)
			}
		case "save_post":
			if got := fmt.Sprint(schema["required"]); got != "[path content]" {
				t.Errorf("save_post: required = %s", got)
			}
		case "git_commit":
			if got := fmt.Sprint(schema["required"]); got != "[message]" {
				t.Errorf("git_commit: required = %s", got)
			}
		default:
			if _, ok := schema["required"]; ok {
				t.Errorf("%s: 不应有 required: %v", name, schema["required"])
			}
		}
	}
	readOnly := []string{"search_posts", "read_post", "git_status", "git_log", "git_diff"}
	for _, name := range readOnly {
		if !byName[name].Annotations.ReadOnlyHint {
			t.Errorf("%s 应标 ReadOnlyHint", name)
		}
	}
	create, save := byName["create_post"].Annotations, byName["save_post"].Annotations
	if create.ReadOnlyHint || *create.DestructiveHint || *create.OpenWorldHint || create.IdempotentHint {
		t.Errorf("create_post annotations = %#v", create)
	}
	if save.ReadOnlyHint || !*save.DestructiveHint || *save.OpenWorldHint || save.IdempotentHint {
		t.Errorf("save_post annotations = %#v", save)
	}
	commit, push := byName["git_commit"].Annotations, byName["git_push"].Annotations
	if commit.ReadOnlyHint || *commit.DestructiveHint || *commit.OpenWorldHint || commit.IdempotentHint {
		t.Errorf("git_commit annotations = %#v", commit)
	}
	if push.ReadOnlyHint || *push.DestructiveHint || !*push.OpenWorldHint || !push.IdempotentHint {
		t.Errorf("git_push annotations = %#v", push)
	}

	prompts, err := cs.ListPrompts(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(prompts.Prompts) != 1 || prompts.Prompts[0].Name != "git_commit_message" {
		t.Fatalf("prompts = %#v", prompts.Prompts)
	}
}

func TestSearchPosts(t *testing.T) {
	env := newTestEnv(t)
	cs := connect(t, env.srv)

	var out searchPostsOut
	mustCall(t, cs, "search_posts", map[string]any{}, &out)
	if out.Total != 2 || out.TotalPages != 1 || out.HasNext || out.Page != 1 || out.PerPage != defaultSearchPerPage {
		t.Fatalf("out = %#v", out)
	}
	if len(out.Posts) != 2 || out.Posts[0].Path != "post/hello/index.md" || out.Posts[0].Title != "Hello Hugo" ||
		out.Posts[0].GitPath != "content/post/hello/index.md" ||
		out.Posts[0].Date != "2026-01-02" || !slices.Equal(out.Posts[0].Tags, []string{"go", "hugo"}) {
		t.Fatalf("posts = %#v", out.Posts)
	}
	if out.Posts[1].Path != "post/old/index.md" {
		t.Fatalf("应按日期降序，posts = %#v", out.Posts)
	}

	mustCall(t, cs, "search_posts", map[string]any{"query": "old"}, &out)
	if out.Total != 1 || out.Posts[0].Path != "post/old/index.md" {
		t.Fatalf("query 结果 = %#v", out)
	}
	mustCall(t, cs, "search_posts", map[string]any{"tag": "hugo"}, &out)
	if out.Total != 1 {
		t.Fatalf("tag 结果 = %#v", out)
	}
	mustCall(t, cs, "search_posts", map[string]any{"tag": "nope"}, &out)
	if out.Total != 0 || out.Posts == nil || len(out.Posts) != 0 {
		t.Fatalf("空结果应是 [] 而非 null: %#v", out.Posts)
	}
	// 分页参数钳制：page ≥ 1，per_page ∈ [1, 50]；负数是 agent 能稳定传到的
	// 输入，不能放进 posts.GetPosts 的切片计算（perPage < 0 会越界 panic）
	mustCall(t, cs, "search_posts", map[string]any{"page": 0, "per_page": 1000}, &out)
	if out.Page != 1 || out.PerPage != maxSearchPerPage {
		t.Fatalf("分页钳制 = %#v", out)
	}
	mustCall(t, cs, "search_posts", map[string]any{"per_page": -5}, &out)
	if out.PerPage != 1 || out.Total != 2 || len(out.Posts) != 1 {
		t.Fatalf("负数 per_page 钳制 = %#v", out)
	}
	mustCall(t, cs, "search_posts", map[string]any{"per_page": 1}, &out)
	if out.Total != 2 || out.TotalPages != 2 || !out.HasNext || len(out.Posts) != 1 {
		t.Fatalf("分页结果 = %#v", out)
	}
}

func TestReadPost(t *testing.T) {
	env := newTestEnv(t)
	cs := connect(t, env.srv)

	var out readPostOut
	mustCall(t, cs, "read_post", map[string]any{"path": "post/hello/index.md"}, &out)
	if out.Path != "post/hello/index.md" || out.GitPath != "content/post/hello/index.md" ||
		out.Content != "hello world\n" || out.ModifiedAt == "" || out.MTime == 0 {
		t.Fatalf("out = %#v", out)
	}
	if out.Frontmatter["title"] != "Hello Hugo" {
		t.Fatalf("frontmatter = %#v", out.Frontmatter)
	}
	// 允许 ./ 与目录内的 .、.. 写法，统一成规范相对路径
	mustCall(t, cs, "read_post", map[string]any{"path": "./post/old/../hello/index.md"}, &out)
	if out.Path != "post/hello/index.md" {
		t.Fatalf("规范化路径 = %q", out.Path)
	}

	for path, want := range map[string]string{
		"":                 "path 不能为空",
		"../../etc/passwd": "越界",
		"/etc/passwd":      "相对 content 目录",
		"post/nope.md":     "文件不存在: post/nope.md",
		"post/hello":       "只支持文本文件",
	} {
		mustFail(t, cs, "read_post", map[string]any{"path": path}, want)
	}
	env.write(t, "content/post/pic.png", "\x89PNG")
	mustFail(t, cs, "read_post", map[string]any{"path": "post/pic.png"}, "只支持文本文件")
	// 错误文本不应泄露服务器上的绝对路径
	if text := mustFail(t, cs, "read_post", map[string]any{"path": "post/nope.md"}, "文件不存在"); strings.Contains(text, env.repo) {
		t.Fatalf("错误文本泄露绝对路径: %q", text)
	}
}

func TestCreatePostTool(t *testing.T) {
	env := newTestEnv(t)
	cs := connect(t, env.srv)

	var created createPostOut
	mustCall(t, cs, "create_post", map[string]any{"title": "我的 Go 文章!"}, &created)
	// 不写死日期，避免用例跨午夜偶发失败：只校验日期段长度与 slug 后缀
	if !strings.HasPrefix(created.Path, "post/") ||
		!strings.HasSuffix(created.Path, "-我的-Go-文章/index.md") ||
		len(created.Path) != len("post/2006-01-02-我的-Go-文章/index.md") ||
		created.GitPath != "content/"+created.Path || created.Message != "文章创建成功" {
		t.Fatalf("create_post = %#v", created)
	}
	wantPath := created.Path
	var read readPostOut
	mustCall(t, cs, "read_post", map[string]any{"path": wantPath}, &read)
	if read.Frontmatter["title"] != "我的 Go 文章!" || read.Frontmatter["draft"] != true ||
		!strings.Contains(read.Content, "在这里编写你的文章内容") || read.MTime == 0 {
		t.Fatalf("新建文章 = %#v", read)
	}

	// 含 YAML 特殊字符的标题也能生成合法 frontmatter
	mustCall(t, cs, "create_post", map[string]any{"title": "A: B #c"}, &created)
	mustCall(t, cs, "read_post", map[string]any{"path": created.Path}, &read)
	if read.Frontmatter["title"] != "A: B #c" {
		t.Fatalf("特殊标题 frontmatter = %#v", read.Frontmatter)
	}

	// 同名文章再次创建应报错，且不覆盖已有内容
	mustCall(t, cs, "save_post", map[string]any{
		"path": wantPath, "frontmatter": map[string]any{"title": "我的 Go 文章!"}, "content": "已写好的正文\n",
	}, &savePostOut{})
	mustFail(t, cs, "create_post", map[string]any{"title": "我的 Go 文章!"}, "同名文章已存在")
	mustCall(t, cs, "read_post", map[string]any{"path": wantPath}, &read)
	if read.Content != "已写好的正文" {
		t.Fatalf("重复创建不应覆盖已有正文: %q", read.Content)
	}

	for title, want := range map[string]string{
		"":     "title 不能为空",
		"   ":  "title 不能为空",
		"a\nb": "title 不能包含换行",
		"a\rb": "title 不能包含换行",
	} {
		mustFail(t, cs, "create_post", map[string]any{"title": title}, want)
	}
	// title 必填由 schema 校验
	mustFail(t, cs, "create_post", map[string]any{}, "title")
}

func TestSavePostTool(t *testing.T) {
	env := newTestEnv(t)
	cs := connect(t, env.srv)

	// 更新既有文章：frontmatter 整体替换 + 正文
	var saved savePostOut
	mustCall(t, cs, "save_post", map[string]any{
		"path":        "post/hello/index.md",
		"frontmatter": map[string]any{"title": "Hello Hugo", "date": "2026-01-02", "tags": []any{"go"}},
		"content":     "new body\n",
	}, &saved)
	if saved.Path != "post/hello/index.md" || saved.GitPath != "content/post/hello/index.md" ||
		saved.MTime == 0 || saved.Message != "文件保存成功" {
		t.Fatalf("save_post = %#v", saved)
	}
	var read readPostOut
	mustCall(t, cs, "read_post", map[string]any{"path": "post/hello/index.md"}, &read)
	if read.Content != "new body" || read.Frontmatter["title"] != "Hello Hugo" ||
		fmt.Sprint(read.Frontmatter["tags"]) != "[go]" || read.MTime == 0 {
		t.Fatalf("保存后读取 = %#v", read)
	}

	// 乐观锁：用 read_post 返回的 mtime 可以保存成功
	mustCall(t, cs, "save_post", map[string]any{
		"path":           "post/hello/index.md",
		"frontmatter":    map[string]any{"title": "Hello Hugo"},
		"content":        "second\n",
		"expected_mtime": read.MTime,
	}, &saved)
	mustCall(t, cs, "read_post", map[string]any{"path": "post/hello/index.md"}, &read)
	if read.Content != "second" {
		t.Fatalf("带 expected_mtime 保存后读取 = %q", read.Content)
	}

	// 外部改动后，旧 mtime 保存应冲突且不覆盖；force=true 才强制写入
	env.write(t, "content/post/hello/index.md", "---\ntitle: ext\n---\nexternal\n")
	// 乐观锁容差 1ms，显式把 mtime 拨到未来，避免用例跑得太快时落在容差内
	later := time.Now().Add(10 * time.Second)
	if err := os.Chtimes(filepath.Join(env.repo, "content/post/hello/index.md"), later, later); err != nil {
		t.Fatal(err)
	}
	conflict := mustFail(t, cs, "save_post", map[string]any{
		"path":           "post/hello/index.md",
		"frontmatter":    map[string]any{"title": "Hello Hugo"},
		"content":        "third\n",
		"expected_mtime": saved.MTime,
	}, "已被其他人修改")
	if !strings.Contains(conflict, "read_post") || !strings.Contains(conflict, "force=true") {
		t.Fatalf("冲突提示缺少重试指引: %q", conflict)
	}
	mustCall(t, cs, "read_post", map[string]any{"path": "post/hello/index.md"}, &read)
	if read.Content != "external\n" {
		t.Fatalf("冲突时不应覆盖文件: %q", read.Content)
	}
	mustCall(t, cs, "save_post", map[string]any{
		"path":           "post/hello/index.md",
		"frontmatter":    map[string]any{"title": "Hello Hugo"},
		"content":        "forced\n",
		"expected_mtime": 12345.0,
		"force":          true,
	}, &saved)
	mustCall(t, cs, "read_post", map[string]any{"path": "post/hello/index.md"}, &read)
	if read.Content != "forced" {
		t.Fatalf("force=true 后读取 = %q", read.Content)
	}

	// 新建文件：无 frontmatter 时原样写入，父目录自动创建
	mustCall(t, cs, "save_post", map[string]any{"path": "post/new/raw.md", "content": "raw content\n"}, &saved)
	if saved.Path != "post/new/raw.md" || saved.GitPath != "content/post/new/raw.md" || saved.MTime == 0 {
		t.Fatalf("新建 raw = %#v", saved)
	}
	data, err := os.ReadFile(filepath.Join(env.repo, "content/post/new/raw.md"))
	if err != nil || string(data) != "raw content\n" {
		t.Fatalf("raw 文件内容 = %q, err = %v", data, err)
	}
	// 新建带 frontmatter
	mustCall(t, cs, "save_post", map[string]any{
		"path":        "post/fresh/index.md",
		"frontmatter": map[string]any{"title": "Fresh", "draft": true},
		"content":     "fresh body\n",
	}, &saved)
	mustCall(t, cs, "read_post", map[string]any{"path": "post/fresh/index.md"}, &read)
	if read.Frontmatter["title"] != "Fresh" || read.Frontmatter["draft"] != true || read.Content != "fresh body" {
		t.Fatalf("新建带 frontmatter = %#v", read)
	}

	// 已有 frontmatter 的文章省略 frontmatter 会报错（避免静默抹掉 draft 等字段），
	// 显式传空对象 {} 才清空 frontmatter
	missingFM := mustFail(t, cs, "save_post", map[string]any{
		"path": "post/fresh/index.md", "content": "no fm\n",
	}, "已有 frontmatter")
	if !strings.Contains(missingFM, "frontmatter: {}") {
		t.Fatalf("缺少显式清空的指引: %q", missingFM)
	}
	mustCall(t, cs, "read_post", map[string]any{"path": "post/fresh/index.md"}, &read)
	if read.Frontmatter["title"] != "Fresh" || read.Content != "fresh body" {
		t.Fatalf("省略 frontmatter 报错后文件应保持不变: %#v", read)
	}
	mustCall(t, cs, "save_post", map[string]any{
		"path": "post/fresh/index.md", "frontmatter": map[string]any{}, "content": "bare body\n",
	}, &saved)
	// 注意用新变量：json.Unmarshal 到非 nil map 不会清掉上次解码留下的键
	var cleared readPostOut
	mustCall(t, cs, "read_post", map[string]any{"path": "post/fresh/index.md"}, &cleared)
	if len(cleared.Frontmatter) != 0 || cleared.Content != "bare body\n" {
		t.Fatalf("显式 {} 清空 frontmatter 后 = %#v", cleared)
	}

	// 保存后的改动可被 git_status 看到，并能用 git_commit 一并提交
	var st gitStatusOut
	mustCall(t, cs, "git_status", map[string]any{}, &st)
	if !st.HasChanges || !slices.Contains(st.Untracked, "content/post/new/") ||
		!slices.Contains(st.Untracked, "content/post/fresh/") ||
		!slices.Contains(st.Unstaged, "content/post/hello/index.md") {
		t.Fatalf("save 后 git_status = %#v", st)
	}
	var commit git.CommitResult
	mustCall(t, cs, "git_commit", map[string]any{
		"message": "content: 更新与新增文章",
		"paths": []any{
			"content/post/hello/index.md", "content/post/new/raw.md", "content/post/fresh/index.md",
		},
	}, &commit)
	if len(commit.Files) != 3 || commit.Branch != "main" {
		t.Fatalf("commit = %#v", commit)
	}

	// 路径校验与符号链接越界
	for path, want := range map[string]string{
		"":             "path 不能为空",
		"../x.md":      "越界",
		"/tmp/x.md":    "相对 content 目录",
		"post/pic.png": "只支持文本文件",
	} {
		mustFail(t, cs, "save_post", map[string]any{"path": path, "content": "x"}, want)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(env.repo, "content/post/link.md")); err != nil {
		t.Fatal(err)
	}
	mustFail(t, cs, "save_post", map[string]any{"path": "post/link.md", "content": "pwned\n"}, "访问被拒绝")
	if data, _ := os.ReadFile(outside); string(data) != "orig\n" {
		t.Fatalf("符号链接指向的内容被改写: %q", data)
	}
	// content 必填由 schema 校验
	mustFail(t, cs, "save_post", map[string]any{"path": "post/a.md"}, "content")
}

func TestGitTools(t *testing.T) {
	env := newTestEnv(t)
	env.write(t, "content/post/hello/index.md", "hello changed\n")
	env.write(t, "content/post/new.md", "new\n")
	cs := connect(t, env.srv)

	var st gitStatusOut
	mustCall(t, cs, "git_status", map[string]any{}, &st)
	if st.Branch != "main" || !st.HasChanges {
		t.Fatalf("status = %#v", st)
	}
	// 未跟踪文件同时计入 unstaged（与 /api/git/status、发布页一致的既有语义）
	if !slices.Equal(st.Unstaged, []string{"content/post/hello/index.md", "content/post/new.md"}) ||
		!slices.Equal(st.Untracked, []string{"content/post/new.md"}) || len(st.Staged) != 0 {
		t.Fatalf("status = %#v", st)
	}

	var diff gitDiffOut
	mustCall(t, cs, "git_diff", map[string]any{}, &diff)
	if !strings.Contains(diff.Diff, "+hello changed") || diff.Truncated || diff.Note != "" {
		t.Fatalf("diff = %#v", diff)
	}
	mustCall(t, cs, "git_diff", map[string]any{"staged": true}, &diff)
	if diff.Diff != "" || diff.Note != "没有改动" {
		t.Fatalf("staged diff 应为空: %#v", diff)
	}
	mustCall(t, cs, "git_diff", map[string]any{"stat_only": true}, &diff)
	if !strings.Contains(diff.Diff, "content/post/hello/index.md |") || strings.Contains(diff.Diff, "+hello changed") {
		t.Fatalf("stat diff = %#v", diff)
	}
	mustFail(t, cs, "git_diff", map[string]any{"paths": []any{".."}}, "路径不合法")

	var log gitLogOut
	mustCall(t, cs, "git_log", map[string]any{"count": 1}, &log)
	if len(log.Commits) != 1 || log.Commits[0].Message != "init: 初始化站点" || len(log.Commits[0].Hash) != 40 {
		t.Fatalf("log = %#v", log)
	}
	if log.Commits[0].Stats.Files != 2 {
		t.Fatalf("stats = %#v", log.Commits[0].Stats)
	}

	var commit git.CommitResult
	mustCall(t, cs, "git_commit", map[string]any{
		"message": "content: 更新 hello", "paths": []any{"content/post/hello/index.md"},
	}, &commit)
	if len(commit.Hash) != 40 || commit.Branch != "main" || commit.Subject != "content: 更新 hello" ||
		!slices.Equal(commit.Files, []git.CommitFile{{Status: "M", Path: "content/post/hello/index.md"}}) {
		t.Fatalf("commit = %#v", commit)
	}
	if commit.Hash != strings.TrimSpace(env.git(t, "rev-parse", "HEAD")) {
		t.Fatal("返回的 hash 应等于 HEAD")
	}
	// 只提交了指定路径：新文件仍未跟踪（也就仍在 unstaged 里），没有别的改动
	mustCall(t, cs, "git_status", map[string]any{}, &st)
	if !slices.Equal(st.Untracked, []string{"content/post/new.md"}) ||
		!slices.Equal(st.Unstaged, []string{"content/post/new.md"}) || len(st.Staged) != 0 {
		t.Fatalf("status after commit = %#v", st)
	}

	mustCall(t, cs, "git_commit", map[string]any{"message": "content: 新增文章"}, &commit)
	if !slices.Equal(commit.Files, []git.CommitFile{{Status: "A", Path: "content/post/new.md"}}) {
		t.Fatalf("commit all = %#v", commit)
	}
	mustFail(t, cs, "git_commit", map[string]any{"message": "again"}, "没有需要提交的改动")
	mustFail(t, cs, "git_commit", map[string]any{"message": "x", "paths": []any{"../x"}}, "路径不合法")
	// 把 content 相对路径传进 git_commit：报错并提示改用 git_path
	mustFail(t, cs, "git_commit", map[string]any{"message": "x", "paths": []any{"post/hello/index.md"}}, "git_path")
	mustFail(t, cs, "git_commit", map[string]any{"paths": []any{"content/post/new.md"}}, "message")
}

func TestGitPush(t *testing.T) {
	env := newTestEnv(t)
	cs := connect(t, env.srv)

	mustFail(t, cs, "git_push", map[string]any{}, "推送失败")

	bare := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "-b", "main", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	env.git(t, "remote", "add", "origin", bare)

	var out gitPushOut
	mustCall(t, cs, "git_push", map[string]any{}, &out)
	if out.Remote != "origin" || out.Branch != "main" || out.Message != "推送成功到 origin/main" {
		t.Fatalf("push = %#v", out)
	}
	if head := strings.TrimSpace(env.git(t, "-C", bare, "rev-parse", "HEAD")); head != strings.TrimSpace(env.git(t, "rev-parse", "HEAD")) {
		t.Fatalf("远端 HEAD = %s，本地 HEAD 不一致", head)
	}
	mustFail(t, cs, "git_push", map[string]any{"remote": "nope"}, "推送失败")
}

func TestGitPath(t *testing.T) {
	s := New(testServerName, testVersion, Deps{ContentDir: "/srv/site/content", RepoRoot: "/srv/site"})
	if got := s.gitPath("post/hello/index.md"); got != "content/post/hello/index.md" {
		t.Fatalf("gitPath = %q", got)
	}
	if got := s.gitPath("../../etc/passwd"); got != "" {
		t.Fatalf("越界的 gitPath = %q，应为空", got)
	}
	outside := New(testServerName, testVersion, Deps{ContentDir: "/elsewhere/content", RepoRoot: "/srv/site"})
	if got := outside.gitPath("post/hello/index.md"); got != "" {
		t.Fatalf("内容目录不在仓库下时 gitPath = %q，应为空", got)
	}
}

func TestGitToolsWithoutGitService(t *testing.T) {
	env := newTestEnv(t)
	srv := New(testServerName, testVersion, Deps{ContentDir: filepath.Join(env.repo, "content")})
	cs := connect(t, srv)

	// 先过入参校验再进处理函数：git_commit 必须带 message，其余工具不带参数
	args := map[string]map[string]any{"git_commit": {"message": "x"}}
	for _, name := range []string{"git_status", "git_log", "git_diff", "git_commit", "git_push"} {
		mustFail(t, cs, name, args[name], "git 服务不可用")
	}
	if _, err := cs.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "git_commit_message"}); err == nil {
		t.Fatal("git 服务不可用时 prompt 应报错")
	}
	// 文章工具不依赖 git
	var out searchPostsOut
	mustCall(t, cs, "search_posts", map[string]any{}, &out)
	if out.Total != 2 {
		t.Fatalf("search_posts = %#v", out)
	}
	var created createPostOut
	mustCall(t, cs, "create_post", map[string]any{"title": "无 git 也能写"}, &created)
	if created.Path == "" || created.GitPath != "" {
		t.Fatalf("create_post = %#v（未配置仓库根时不应有 git_path）", created)
	}
	var saved savePostOut
	mustCall(t, cs, "save_post", map[string]any{
		"path": created.Path, "frontmatter": map[string]any{"title": "无 git 也能写"}, "content": "body\n",
	}, &saved)
	if saved.Path != created.Path || saved.GitPath != "" || saved.MTime == 0 {
		t.Fatalf("save_post = %#v", saved)
	}
}

func TestCommitMessagePrompt(t *testing.T) {
	env := newTestEnv(t)
	cs := connect(t, env.srv)

	res, err := cs.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "git_commit_message"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Messages) != 1 || res.Messages[0].Role != roleUser {
		t.Fatalf("messages = %#v", res.Messages)
	}
	clean, ok := res.Messages[0].Content.(*mcp.TextContent)
	if !ok {
		t.Fatalf("content 类型 = %T", res.Messages[0].Content)
	}
	if !strings.Contains(clean.Text, "没有改动") {
		t.Fatalf("干净仓库的 prompt = %q", clean.Text)
	}

	env.write(t, "content/post/hello/index.md", "hello changed\n")
	env.write(t, "content/post/untracked.md", "untracked\n")
	res, err = cs.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "git_commit_message"})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Messages[0].Content.(*mcp.TextContent).Text
	for _, want := range []string{"## 最近提交", "init: 初始化站点", "## 当前状态", "```diff", "+hello changed", "content/post/untracked.md"} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt 缺少 %q:\n%s", want, text)
		}
	}
}

func TestDiffTruncated(t *testing.T) {
	env := newTestEnv(t)
	// 改动已跟踪文件：未跟踪文件不会出现在 git diff 里
	var big strings.Builder
	for i := range 30000 {
		fmt.Fprintf(&big, "line %d\n", i)
	}
	env.write(t, "content/post/hello/index.md", big.String())
	cs := connect(t, env.srv)

	var diff gitDiffOut
	mustCall(t, cs, "git_diff", map[string]any{}, &diff)
	if !diff.Truncated || utf8.RuneCountInString(diff.Diff) != maxDiffRunes {
		t.Fatalf("truncated = %v, len = %d", diff.Truncated, utf8.RuneCountInString(diff.Diff))
	}
	if !strings.Contains(diff.Note, "stat_only=true") {
		t.Fatalf("note = %q", diff.Note)
	}
	mustCall(t, cs, "git_diff", map[string]any{"stat_only": true}, &diff)
	if diff.Truncated {
		t.Fatalf("stat 不应被截断: %#v", diff)
	}
	res, err := cs.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "git_commit_message"})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.Messages[0].Content.(*mcp.TextContent).Text; !strings.Contains(text, "diff 过长已截断") {
		t.Fatalf("prompt 应提示截断:\n%.200s", text)
	}
}

// TestRawHTTP 不经 SDK 客户端，直接按协议发请求，验证线路层面的行为。
func TestRawHTTP(t *testing.T) {
	env := newTestEnv(t)
	ts := httptest.NewServer(env.srv)
	t.Cleanup(ts.Close)

	// 无状态模式只接 POST：GET（独立 SSE 流）返回 405
	resp, err := ts.Client().Get(ts.URL + "/api/mcp")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", resp.StatusCode)
	}

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	resp, err = ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST status = %d: %s", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}
	for _, want := range []string{`"name":"` + testServerName + `"`, `"version":"` + testVersion + `"`, "git_commit"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("initialize 响应缺少 %q:\n%.600s", want, raw)
		}
	}
	if ct := resp.Header.Get("Mcp-Session-Id"); ct != "" {
		t.Fatalf("无状态模式不应下发会话 ID，得到 %q", ct)
	}
}
