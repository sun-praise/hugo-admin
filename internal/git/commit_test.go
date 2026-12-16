package git

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// isolateGitConfig 屏蔽宿主机的全局/系统 git 配置（签名、hooks 路径等），
// Service.runGit 继承进程环境，因此对被测代码同样生效。
func isolateGitConfig(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
}

func runGitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFileT(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// initRepoT 创建只有 git 身份配置的空仓库（无提交）。
func initRepoT(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitT(t, repo, "init", "-b", "main")
	runGitT(t, repo, "config", "user.name", "测试")
	runGitT(t, repo, "config", "user.email", "test@test.local")
	return repo
}

// setupCleanRepo 构造含一次初始提交（content/post/a.md）的仓库与 Service。
func setupCleanRepo(t *testing.T) (string, *Service) {
	t.Helper()
	isolateGitConfig(t)
	repo := initRepoT(t)
	writeFileT(t, repo, "content/post/a.md", "a\n")
	runGitT(t, repo, "add", "-A")
	runGitT(t, repo, "commit", "-m", "init")
	svc, err := New(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	return repo, svc
}

func TestCurrentBranch(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	if got := svc.CurrentBranch(); got != "main" {
		t.Fatalf("CurrentBranch = %q", got)
	}
	runGitT(t, repo, "checkout", "--detach")
	if got := svc.CurrentBranch(); got != "" {
		t.Fatalf("detached CurrentBranch = %q", got)
	}
}

func TestCommitChangesAll(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	writeFileT(t, repo, "content/post/a.md", "a changed\n")
	writeFileT(t, repo, "content/post/b/new.md", "new\n")

	res, err := svc.CommitChanges("feat: 更新文章\n\n正文说明", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD")); res.Hash != want {
		t.Fatalf("Hash = %q, want %q", res.Hash, want)
	}
	if res.Branch != "main" || res.Subject != "feat: 更新文章" {
		t.Fatalf("result = %#v", res)
	}
	want := []CommitFile{
		{Status: "M", Path: "content/post/a.md"},
		{Status: "A", Path: "content/post/b/new.md"},
	}
	if !slices.Equal(res.Files, want) {
		t.Fatalf("Files = %#v, want %#v", res.Files, want)
	}
	if got := runGitT(t, repo, "status", "--porcelain"); strings.TrimSpace(got) != "" {
		t.Fatalf("提交后仍有改动: %q", got)
	}
	if got := strings.TrimSpace(runGitT(t, repo, "log", "-1", "--format=%B")); got != "feat: 更新文章\n\n正文说明" {
		t.Fatalf("提交信息 = %q", got)
	}
}

func TestCommitChangesPathsOnlyLeavesOtherStaged(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	writeFileT(t, repo, "content/post/a.md", "a changed\n")
	writeFileT(t, repo, "content/post/other.md", "other\n")
	runGitT(t, repo, "add", "content/post/other.md")

	res, err := svc.CommitChanges("fix: 只提交 a", []string{"./content/post/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	want := []CommitFile{{Status: "M", Path: "content/post/a.md"}}
	if !slices.Equal(res.Files, want) {
		t.Fatalf("Files = %#v, want %#v", res.Files, want)
	}
	// 事先暂存的无关文件不被带入提交，仍留在暂存区
	if got := runGitT(t, repo, "status", "--porcelain"); got != "A  content/post/other.md\n" {
		t.Fatalf("status = %q", got)
	}
}

func TestCommitChangesNewFileAndDeletion(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	writeFileT(t, repo, "content/post/new.md", "new\n")
	res, err := svc.CommitChanges("add new", []string{"content/post/new.md"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []CommitFile{{Status: "A", Path: "content/post/new.md"}}; !slices.Equal(res.Files, want) {
		t.Fatalf("Files = %#v, want %#v", res.Files, want)
	}

	if err := os.Remove(filepath.Join(repo, "content/post/a.md")); err != nil {
		t.Fatal(err)
	}
	res, err = svc.CommitChanges("remove a", []string{"content/post/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []CommitFile{{Status: "D", Path: "content/post/a.md"}}; !slices.Equal(res.Files, want) {
		t.Fatalf("Files = %#v, want %#v", res.Files, want)
	}
}

func TestCommitChangesNothingToCommit(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	before := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD"))
	for name, paths := range map[string][]string{"all": nil, "paths": {"content/post/a.md"}} {
		_, err := svc.CommitChanges("empty", paths)
		if !errors.Is(err, ErrNothingToCommit) {
			t.Fatalf("%s: err = %v, want ErrNothingToCommit", name, err)
		}
	}
	if after := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD")); after != before {
		t.Fatalf("HEAD 变了: %s -> %s", before, after)
	}
}

func TestCommitChangesEmptyMessage(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	before := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD"))
	writeFileT(t, repo, "content/post/a.md", "changed\n")
	if _, err := svc.CommitChanges("   \n", nil); err == nil || !strings.Contains(err.Error(), "提交信息不能为空") {
		t.Fatalf("err = %v", err)
	}
	if after := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD")); after != before {
		t.Fatal("空提交信息不应产生提交")
	}
}

func TestCommitChangesInvalidPaths(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	before := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD"))
	writeFileT(t, repo, "content/post/a.md", "changed\n")
	for _, p := range []string{
		"", " ", "/etc/passwd", "../outside.md", "content/../../x", ".",
		".git/config", "content/post/../../.git/config", "-A", "*.md",
		"content/[a].md", ":(glob)x", ":!content/post/a.md",
	} {
		if _, err := svc.CommitChanges("x", []string{p}); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("path %q: err = %v, want ErrInvalidPath", p, err)
		}
	}
	if after := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD")); after != before {
		t.Fatal("非法路径不应产生提交")
	}
	// 非法路径不应残留暂存：a.md 只在工作区改动
	if got := runGitT(t, repo, "status", "--porcelain"); got != " M content/post/a.md\n" {
		t.Fatalf("status = %q", got)
	}
}

func TestCommitChangesUnknownPath(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	before := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD"))
	_, err := svc.CommitChanges("x", []string{"content/post/nope.md"})
	if err == nil || errors.Is(err, ErrNothingToCommit) || errors.Is(err, ErrInvalidPath) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "content/post/nope.md") {
		t.Fatalf("错误信息应包含路径: %v", err)
	}
	if after := strings.TrimSpace(runGitT(t, repo, "rev-parse", "HEAD")); after != before {
		t.Fatal("未知路径不应产生提交")
	}
}

func TestCommitChangesRootCommit(t *testing.T) {
	isolateGitConfig(t)
	repo := initRepoT(t)
	svc, err := New(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeFileT(t, repo, "content/post/first.md", "first\n")
	res, err := svc.CommitChanges("init", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 根提交没有父节点，diff-tree 需要配合 --root 才能列出文件
	if want := []CommitFile{{Status: "A", Path: "content/post/first.md"}}; !slices.Equal(res.Files, want) {
		t.Fatalf("Files = %#v, want %#v", res.Files, want)
	}
	if res.Branch != "main" || len(res.Hash) != 40 {
		t.Fatalf("result = %#v", res)
	}
}

func TestCommitChangesNotRepo(t *testing.T) {
	svc, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CommitChanges("x", nil); !errors.Is(err, errNotGitRepo) {
		t.Fatalf("err = %v", err)
	}
	if _, err := svc.Diff(DiffOptions{}); !errors.Is(err, errNotGitRepo) {
		t.Fatalf("err = %v", err)
	}
}

func TestDiff(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	writeFileT(t, repo, "content/post/a.md", "a changed\n")
	writeFileT(t, repo, "content/post/other.md", "other\n")
	runGitT(t, repo, "add", "content/post/other.md")

	// 默认：工作区相对暂存区；未跟踪文件不出现在 diff 里
	out, err := svc.Diff(DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "+a changed") || strings.Contains(out, "+other") {
		t.Fatalf("unstaged diff = %q", out)
	}
	// 已暂存
	out, err = svc.Diff(DiffOptions{Staged: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "+other") || strings.Contains(out, "+a changed") {
		t.Fatalf("staged diff = %q", out)
	}
	// 只要 stat 摘要
	out, err = svc.Diff(DiffOptions{StatOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "content/post/a.md |") || strings.Contains(out, "+a changed") {
		t.Fatalf("stat diff = %q", out)
	}
	// 限定路径：只看 other.md 的已暂存改动
	writeFileT(t, repo, "content/post/c.md", "c\n")
	runGitT(t, repo, "add", "content/post/c.md")
	out, err = svc.Diff(DiffOptions{Staged: true, Paths: []string{"content/post/c.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "+c") || strings.Contains(out, "+other") {
		t.Fatalf("path diff = %q", out)
	}
	// 路径校验与提交共用
	if _, err := svc.Diff(DiffOptions{Paths: []string{".."}}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("err = %v", err)
	}
}

// TestDiffIgnoresTextconv 验证 --no-textconv 生效：仓库配置了把小写转大写
// 的 textconv 时，普通 git diff 输出转换后的内容，Diff 仍输出原始内容。
func TestDiffIgnoresTextconv(t *testing.T) {
	repo, svc := setupCleanRepo(t)
	// textconv 命令以文件路径作为最后一个参数被调用
	runGitT(t, repo, "config", "diff.up.textconv", "awk '{print toupper($0)}'")
	writeFileT(t, repo, ".gitattributes", "*.md diff=up\n")
	runGitT(t, repo, "add", ".gitattributes")
	runGitT(t, repo, "commit", "-m", "attributes")

	writeFileT(t, repo, "content/post/a.md", "secret\n")
	// 前置条件：仓库配置本身确实会触发 textconv
	if plain := runGitT(t, repo, "diff"); !strings.Contains(plain, "+SECRET") {
		t.Fatalf("前置条件不成立，普通 git diff = %q", plain)
	}
	out, err := svc.Diff(DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "+secret") || strings.Contains(out, "+SECRET") {
		t.Fatalf("Diff 应输出原始内容，得到 %q", out)
	}
}
