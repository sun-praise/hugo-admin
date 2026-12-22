package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// setupRepo 构造测试仓库：2 个固定日期提交 + staged/unstaged/untracked
// 各一个文件 + bare 远程。commit hash 由固定 author/committer 日期决定，
// Python 契约测试与 Go 回放构造完全相同的序列。
func setupRepo(t *testing.T) (repoDir, bareDir string) {
	t.Helper()
	base := t.TempDir()
	repoDir = filepath.Join(base, "repo")
	bareDir = filepath.Join(base, "remote.git")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	run := func(dir string, env map[string]string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	mustWrite := func(rel, content string) {
		t.Helper()
		path := filepath.Join(repoDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	run(repoDir, nil, "init", "-b", "main")
	run(repoDir, nil, "config", "user.name", "契约测试")
	run(repoDir, nil, "config", "user.email", "contract@test.local")

	d1 := map[string]string{
		"GIT_AUTHOR_DATE":    "2026-01-01T12:00:00+08:00",
		"GIT_COMMITTER_DATE": "2026-01-01T12:00:00+08:00",
	}
	mustWrite("content/post/a.md", "a\n")
	run(repoDir, d1, "add", "-A")
	run(repoDir, d1, "commit", "-m", "init: 第一提交")

	d2 := map[string]string{
		"GIT_AUTHOR_DATE":    "2026-01-02T08:30:00+08:00",
		"GIT_COMMITTER_DATE": "2026-01-02T08:30:00+08:00",
	}
	mustWrite("content/post/b.md", "b\n")
	run(repoDir, d2, "add", "-A")
	run(repoDir, d2, "commit", "-m", "feat: 第二提交（含|竖线）")

	// 工作区状态：d.md staged、b.md 修改、c.md 未跟踪
	mustWrite("content/post/d.md", "d\n")
	run(repoDir, nil, "add", "content/post/d.md")
	mustWrite("content/post/b.md", "b changed\n")
	mustWrite("content/post/c.md", "c\n")

	run(base, nil, "init", "-b", "main", "--bare", bareDir)
	run(repoDir, nil, "remote", "add", "origin", bareDir)
	return repoDir, bareDir
}

func TestGetStatus(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, err := New(repoDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	st := svc.GetStatus()
	if st["success"] != true || st["has_changes"] != true {
		t.Fatalf("status = %#v", st)
	}
	if fmt.Sprint(st["staged"]) != "[content/post/d.md]" {
		t.Fatalf("staged = %#v", st["staged"])
	}
	if fmt.Sprint(st["unstaged"]) != "[content/post/b.md content/post/c.md]" {
		// Python 语义：untracked（"?? "）的 Y 位是 '?'，同样计入 unstaged
		t.Fatalf("unstaged = %#v", st["unstaged"])
	}
	if fmt.Sprint(st["untracked"]) != "[content/post/c.md]" {
		t.Fatalf("untracked = %#v", st["untracked"])
	}
}

func TestGetStatusNotRepo(t *testing.T) {
	svc, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	st := svc.GetStatus()
	if st["success"] != false || st["message"] != "当前目录不是有效的 git 仓库" {
		t.Fatalf("status = %#v", st)
	}
	// 非 repo 响应只有三个字段（对齐 Python）
	if len(st) != 3 {
		t.Fatalf("字段数 = %d: %#v", len(st), st)
	}
}

func TestGetRecentCommits(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)
	result := svc.GetRecentCommits(10)
	if result["success"] != true {
		t.Fatalf("result = %#v", result)
	}
	commits := result["commits"].([]CommitItem)
	if len(commits) != 2 {
		t.Fatalf("commits = %d", len(commits))
	}
	first := commits[0]
	if first.Author != "契约测试" || first.Email != "contract@test.local" {
		t.Fatalf("author = %#v", first)
	}
	if first.Message != "feat: 第二提交（含|竖线）" {
		t.Fatalf("message = %q", first.Message)
	}
	if !strings.Contains(first.Date, "2026-01-02") {
		t.Fatalf("date = %q", first.Date)
	}
	if first.Refs != "HEAD -> main" {
		t.Fatalf("refs = %q", first.Refs)
	}
	if first.Stats.Files != 1 || first.Stats.Insertions != 1 || first.Stats.Deletions != 0 {
		t.Fatalf("stats = %#v", first.Stats)
	}
}

func TestPush(t *testing.T) {
	repoDir, bareDir := setupRepo(t)
	svc, _ := New(repoDir, nil)

	ok, msg := svc.Push("origin", "", false)
	if !ok || msg != "推送成功到 origin/main" {
		t.Fatalf("push = %v %q", ok, msg)
	}
	// bare 已有 main
	out, err := exec.Command("git", "-C", bareDir, "rev-parse", "HEAD").CombinedOutput()
	if err != nil {
		t.Fatalf("bare HEAD: %v", err)
	}
	if len(strings.TrimSpace(string(out))) != 40 {
		t.Fatalf("bare HEAD = %q", out)
	}
}

func TestPublishSystem(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)

	result := svc.PublishSystem("release: 测试发布")
	if result["success"] != true {
		t.Fatalf("result = %#v", result)
	}
	if result["message"] != "系统发布成功，GitHub Actions 将自动构建站点" {
		t.Fatalf("message = %#v", result["message"])
	}
	// 无改动时拒绝
	result = svc.PublishSystem("again")
	if result["success"] != false || result["message"] != "没有需要发布的改动" {
		t.Fatalf("再次发布 = %#v", result)
	}
}

func TestCommitNothing(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)
	// 先推掉所有改动？直接在干净仓库上 commit
	exec.Command("git", "-C", repoDir, "add", "-A").Run()
	exec.Command("git", "-C", repoDir, "-c", "user.name=x", "-c", "user.email=x@x", "commit", "-m", "clean").Run()
	ok, hash, msg := svc.Commit("empty")
	if ok || hash != "" || msg != "没有需要提交的改动" {
		t.Fatalf("commit = %v %q %q", ok, hash, msg)
	}
}

func TestCommitNothingStaged(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)
	// 初始 d.md 已暂存；清空暂存区但保留 b.md / c.md 的工作区改动
	if ok, msg := svc.UnstageAll(); !ok {
		t.Fatalf("unstage all = %q", msg)
	}
	// git 对这种情况的提示打在 stdout（"no changes added to commit"），stderr 为空
	ok, hash, msg := svc.Commit("x")
	if ok || hash != "" || msg != "暂存区为空，请先暂存要提交的文件" {
		t.Fatalf("commit = %v %q %q", ok, hash, msg)
	}
}

func TestCommitStaged(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)

	ok, hash, msg := svc.Commit("feat: 只提交已暂存")
	if !ok || msg != "提交成功: feat: 只提交已暂存" {
		t.Fatalf("commit = %v %q %q", ok, hash, msg)
	}
	if len(hash) != 40 {
		t.Fatalf("hash = %q", hash)
	}
	out, _ := exec.Command("git", "-C", repoDir, "rev-parse", "HEAD").Output()
	if strings.TrimSpace(string(out)) != hash {
		t.Fatalf("HEAD = %q, hash = %q", out, hash)
	}
	// 只有已暂存的 d.md 进了提交；b.md 的修改与未跟踪的 c.md 仍留在工作区
	st := svc.GetStatus()
	if fmt.Sprint(st["staged"]) != "[]" || fmt.Sprint(st["untracked"]) != "[content/post/c.md]" {
		t.Fatalf("status after commit = %#v", st)
	}
	numstat, _ := exec.Command("git", "-C", repoDir, "show", "--numstat", "--format=", "HEAD").Output()
	if !strings.Contains(string(numstat), "content/post/d.md") || strings.Contains(string(numstat), "content/post/b.md") {
		t.Fatalf("HEAD numstat = %q", numstat)
	}
}

func TestStageUnstage(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)

	if ok, msg := svc.Stage(nil); ok || msg != "没有指定要暂存的文件" {
		t.Fatalf("stage 空 = %v %q", ok, msg)
	}
	if ok, msg := svc.Stage([]string{"content/post/c.md"}); !ok {
		t.Fatalf("stage c.md = %v %q", ok, msg)
	}
	if ok, msg := svc.Unstage([]string{"content/post/d.md"}); !ok {
		t.Fatalf("unstage d.md = %v %q", ok, msg)
	}
	st := svc.GetStatus()
	if fmt.Sprint(st["staged"]) != "[content/post/c.md]" {
		t.Fatalf("staged = %#v", st["staged"])
	}
	// 取消暂存不丢改动：d.md 回到未跟踪，b.md 的修改仍在
	if fmt.Sprint(st["untracked"]) != "[content/post/d.md]" {
		t.Fatalf("untracked = %#v", st["untracked"])
	}

	// 不存在的路径 / 仓库外路径由 git 拒绝
	if ok, _ := svc.Stage([]string{"nope/xyz.md"}); ok {
		t.Fatal("不存在的路径不应暂存成功")
	}
	if ok, _ := svc.Stage([]string{"../../outside.md"}); ok {
		t.Fatal("仓库外路径不应暂存成功")
	}

	if ok, msg := svc.UnstageAll(); !ok {
		t.Fatalf("unstage all = %q", msg)
	}
	st = svc.GetStatus()
	if fmt.Sprint(st["staged"]) != "[]" || st["has_changes"] != true {
		t.Fatalf("unstage all 后 status = %#v", st)
	}
}

func TestUnstageRenameEntry(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)
	if out, err := exec.Command("git", "-C", repoDir, "mv", "content/post/a.md", "content/post/renamed.md").CombinedOutput(); err != nil {
		t.Fatalf("git mv: %v\n%s", err, out)
	}
	st := svc.GetStatus()
	if got := fmt.Sprint(st["staged"]); !strings.Contains(got, "content/post/a.md -> content/post/renamed.md") {
		t.Fatalf("staged = %s", got)
	}
	// 用 status 返回的 "old -> new" 条目取消暂存：两侧都应退出暂存区
	if ok, msg := svc.Unstage([]string{"content/post/a.md -> content/post/renamed.md"}); !ok {
		t.Fatalf("unstage rename = %q", msg)
	}
	st = svc.GetStatus()
	if got := fmt.Sprint(st["staged"]); strings.Contains(got, "renamed.md") {
		t.Fatalf("重命名仍在暂存区: %s", got)
	}
	if got := fmt.Sprint(st["untracked"]); !strings.Contains(got, "content/post/renamed.md") {
		t.Fatalf("untracked = %s", got)
	}
}

func TestStatusChinesePathRoundTrip(t *testing.T) {
	repoDir, _ := setupRepo(t)
	name := "content/post/你好 世界.md"
	if err := os.WriteFile(filepath.Join(repoDir, name), []byte("中文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc, _ := New(repoDir, nil)
	st := svc.GetStatus()
	got := fmt.Sprint(st["untracked"])
	if !strings.Contains(got, name) || strings.Contains(got, `\344`) {
		t.Fatalf("untracked 应含原样中文路径: %s", got)
	}
	// status 返回的条目可直接回传给 add
	if ok, msg := svc.Stage([]string{name}); !ok {
		t.Fatalf("stage 中文路径 = %q", msg)
	}
	if got := fmt.Sprint(svc.GetStatus()["staged"]); !strings.Contains(got, name) {
		t.Fatalf("staged = %s", got)
	}
}

func TestPathspecs(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"a.md"}, "[a.md]"},
		{[]string{"old.md -> new.md"}, "[old.md new.md]"},
		{[]string{`"old name.md" -> "new name.md"`}, "[old name.md new name.md]"},
		{[]string{`"with \"quote\".md"`}, `[with "quote".md]`},
		{[]string{`"ctrl\ttab.md"`}, "[ctrl\ttab.md]"},
		{[]string{`"\344\275\240.md"`}, "[你.md]"},
		{[]string{""}, "[]"},
	}
	for _, c := range cases {
		if got := fmt.Sprint(pathspecs(c.in)); got != c.want {
			t.Errorf("pathspecs(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestUnquotePath(t *testing.T) {
	cases := []struct{ in, want string }{
		{`"\a\b\f\v.md"`, "\a\b\f\v.md"},
		{`"\r\n.md"`, "\r\n.md"},
		{`"\t.md"`, "\t.md"},
		// 非法八进制 / 位数不足：反斜杠原样保留，不吞掉后面的字符
		{`"\78x.md"`, `\78x.md`},
		{`"\12"`, `\12`},
		// 末尾孤立反斜杠
		{`"a\"`, `a\`},
		// 未知转义：只去掉反斜杠
		{`"\8.md"`, "8.md"},
		// 没有成对引号：原样返回
		{`"unterminated.md`, `"unterminated.md`},
		{`plain.md`, `plain.md`},
	}
	for _, c := range cases {
		if got := unquotePath(c.in); got != c.want {
			t.Errorf("unquotePath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCommitHookRejected(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)
	hook := filepath.Join(repoDir, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho \"hook says no\" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	ok, hash, msg := svc.Commit("feat: 会被钩子拒绝")
	if ok || hash != "" || !strings.HasPrefix(msg, "提交失败:") || !strings.Contains(msg, "hook says no") {
		t.Fatalf("commit = %v %q %q", ok, hash, msg)
	}
	// 提交被拒不丢暂存区：d.md 仍是已暂存
	if got := fmt.Sprint(svc.GetStatus()["staged"]); got != "[content/post/d.md]" {
		t.Fatalf("staged after rejected commit = %s", got)
	}
}

func TestIndexWriteBlockedByLock(t *testing.T) {
	repoDir, _ := setupRepo(t)
	svc, _ := New(repoDir, nil)

	if ok, msg := svc.Unstage(nil); ok || msg != "没有指定要取消暂存的文件" {
		t.Fatalf("unstage 空 = %v %q", ok, msg)
	}
	if ok, msg := svc.Unstage([]string{"../../outside.md"}); ok || !strings.Contains(msg, "路径不合法") {
		t.Fatalf("unstage 越界 = %v %q", ok, msg)
	}

	// 残留的 index.lock（另一个 git 进程 / 崩溃遗留）让 add / reset 失败，错误原样带出
	lock := filepath.Join(repoDir, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(lock) })
	if ok, msg := svc.Unstage([]string{"content/post/d.md"}); ok || !strings.HasPrefix(msg, "取消暂存失败:") || !strings.Contains(msg, "index.lock") {
		t.Fatalf("unstage with index.lock = %v %q", ok, msg)
	}
	if ok, msg := svc.UnstageAll(); ok || !strings.Contains(msg, "index.lock") {
		t.Fatalf("unstage all with index.lock = %v %q", ok, msg)
	}
	if ok, msg := svc.Stage([]string{"content/post/c.md"}); ok || !strings.Contains(msg, "index.lock") {
		t.Fatalf("stage with index.lock = %v %q", ok, msg)
	}

	// 锁解除后恢复
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if ok, msg := svc.Unstage([]string{"content/post/d.md"}); !ok {
		t.Fatalf("unstage after lock removed = %q", msg)
	}
}

func TestStageQuotedPathRoundTrip(t *testing.T) {
	repoDir, _ := setupRepo(t)
	name := "content/post/ctrl\ttab.md"
	if err := os.WriteFile(filepath.Join(repoDir, name), []byte("tab\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc, _ := New(repoDir, nil)
	// 含控制字符的路径即使关闭 quotePath 仍会被 git 加引号转义
	entry := ""
	for _, u := range svc.GetStatus()["untracked"].([]string) {
		if strings.Contains(u, "tab.md") {
			entry = u
		}
	}
	if entry != `"content/post/ctrl\ttab.md"` {
		t.Fatalf("entry = %q", entry)
	}
	if ok, msg := svc.Stage([]string{entry}); !ok {
		t.Fatalf("stage 转义路径 = %q", msg)
	}
	if got := fmt.Sprint(svc.GetStatus()["staged"]); !strings.Contains(got, entry) {
		t.Fatalf("staged = %s", got)
	}
	if ok, msg := svc.Unstage([]string{entry}); !ok {
		t.Fatalf("unstage 转义路径 = %q", msg)
	}
	if got := fmt.Sprint(svc.GetStatus()["untracked"]); !strings.Contains(got, entry) {
		t.Fatalf("untracked = %s", got)
	}
}
