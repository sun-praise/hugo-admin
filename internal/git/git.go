// Package git 封装 Hugo 仓库的 git 操作：status/stage/unstage/commit/commits/push/publish_system，
// 以及面向 MCP 工具的 diff 与「暂存并提交」（见 commit.go）。
// 行为逐条对齐 services/git_service.py（shell out 到 git 命令）。
package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// PushRecorder 记录推送历史（database 批次接入 sqlite 后实现）。
type PushRecorder interface {
	RecordPush(remote, branch, fromSHA, toSHA string, commitCount int, commitMessage, message string, success bool)
}

type Service struct {
	repoPath string
	db       PushRecorder // 可为 nil（no-op，对齐 Python database=None）

	// writeMu 串行化所有要抢 index.lock 的写操作：CommitChanges 与发布路径
	// （AddAll / Commit / PublishSystem）。
	writeMu sync.Mutex
}

func New(repoPath string, db PushRecorder) (*Service, error) {
	st, err := os.Stat(repoPath)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("仓库路径不存在: %s", repoPath)
	}
	return &Service{repoPath: repoPath, db: db}, nil
}

// runGit 对齐 _run_git_command：check=false 时 CalledProcessError 不抛出。
func (s *Service) runGit(check bool, args ...string) (bool, string, string) {
	cmd := exec.Command("git", args...)
	cmd.Dir = s.repoPath
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	ok := err == nil
	if !ok && check {
		if _, isExit := err.(*exec.ExitError); !isExit {
			return false, stdout.String(), err.Error()
		}
	}
	return ok, stdout.String(), stderr.String()
}

// IsGitRepo 对齐 Python：仅认 .git 目录（worktree/submodule 的 .git 文件不算）。
func (s *Service) IsGitRepo() bool {
	st, err := os.Stat(filepath.Join(s.repoPath, ".git"))
	return err == nil && st.IsDir()
}

// GetStatus 对齐 get_status：porcelain 输出解析为 staged/unstaged/untracked。
// 关闭 core.quotePath：非 ASCII 路径（中文文件名）原样输出，条目可直接回传给 Stage/Unstage。
func (s *Service) GetStatus() map[string]any {
	if !s.IsGitRepo() {
		return map[string]any{
			"success":     false,
			"has_changes": false,
			"message":     "当前目录不是有效的 git 仓库",
		}
	}
	ok, stdout, stderr := s.runGit(true, "-c", "core.quotePath=false", "status", "--porcelain")
	if !ok {
		return map[string]any{
			"success":     false,
			"has_changes": false,
			"message":     fmt.Sprintf("获取 git 状态失败: %s", stderr),
		}
	}

	staged, unstaged, untracked := []string{}, []string{}, []string{}
	// 不对整体输出 TrimSpace：porcelain 首行的 X 位可能是空格
	// （" M file"），整体 strip 会剥掉它导致首条目丢字符/误分类
	for _, line := range strings.Split(stdout, "\n") {
		if line == "" {
			continue
		}
		status := line[:2]
		filePath := strings.TrimSpace(line[3:])
		if status[0] != ' ' && status[0] != '?' {
			staged = append(staged, filePath)
		}
		if status[1] != ' ' {
			unstaged = append(unstaged, filePath)
		}
		if status == "??" {
			untracked = append(untracked, filePath)
		}
	}
	return map[string]any{
		"success":     true,
		"has_changes": len(staged) > 0 || len(unstaged) > 0 || len(untracked) > 0,
		"staged":      staged,
		"unstaged":    unstaged,
		"untracked":   untracked,
		"message":     "获取状态成功",
	}
}

// AddAll 对齐 add_all。
func (s *Service) AddAll() (bool, string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.addAll()
}

func (s *Service) addAll() (bool, string) {
	ok, _, stderr := s.runGit(true, "add", "-A")
	if ok {
		return true, "已添加所有改动到暂存区"
	}
	return false, fmt.Sprintf("添加文件失败: %s", stderr)
}

// Commit 对齐 commit：nil 消息用时间戳默认值，只提交已暂存内容。
// 返回 ok、新提交 hash（失败为空）、提示消息。
func (s *Service) Commit(message string) (bool, string, string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.commit(message)
}

func (s *Service) commit(message string) (bool, string, string) {
	if message == "" {
		message = "Update blog content - " + time.Now().Format("2006-01-02 15:04:05")
	}
	ok, stdout, stderr := s.runGit(true, "commit", "-m", message)
	if ok {
		hash, _ := s.headHash()
		return true, hash, fmt.Sprintf("提交成功: %s", message)
	}
	// 空提交的提示打在 stdout（stderr 为空），三种文案按暂存区 / 工作区状态区分
	out := stdout + stderr
	switch {
	case strings.Contains(out, "nothing added to commit"), strings.Contains(out, "no changes added to commit"):
		return false, "", "暂存区为空，请先暂存要提交的文件"
	case strings.Contains(out, "nothing to commit"):
		return false, "", "没有需要提交的改动"
	}
	return false, "", fmt.Sprintf("提交失败: %s", stderr)
}

// Stage 对应 git add -- <paths>：paths 为 GetStatus 返回的条目，重命名
// 条目 "old -> new" 两侧都会加入。空列表或路径不合法直接报错。
func (s *Service) Stage(paths []string) (bool, string) {
	args, err := cleanRepoPaths(pathspecs(paths))
	if err != nil {
		return false, fmt.Sprintf("暂存失败: %s", err)
	}
	if len(args) == 0 {
		return false, "没有指定要暂存的文件"
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ok, _, stderr := s.runGit(true, append([]string{"add", "--"}, args...)...)
	if ok {
		return true, fmt.Sprintf("已暂存 %d 个文件", len(paths))
	}
	return false, fmt.Sprintf("暂存失败: %s", strings.TrimSpace(stderr))
}

// Unstage 对应 git reset -q HEAD -- <paths>：只动暂存区，工作区不变。
func (s *Service) Unstage(paths []string) (bool, string) {
	args, err := cleanRepoPaths(pathspecs(paths))
	if err != nil {
		return false, fmt.Sprintf("取消暂存失败: %s", err)
	}
	if len(args) == 0 {
		return false, "没有指定要取消暂存的文件"
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ok, _, stderr := s.runGit(true, append([]string{"reset", "-q", "HEAD", "--"}, args...)...)
	if ok {
		return true, fmt.Sprintf("已取消暂存 %d 个文件", len(paths))
	}
	return false, fmt.Sprintf("取消暂存失败: %s", strings.TrimSpace(stderr))
}

// UnstageAll 对应 git reset -q（mixed）：整个暂存区回到 HEAD，工作区不变。
func (s *Service) UnstageAll() (bool, string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ok, _, stderr := s.runGit(true, "reset", "-q")
	if ok {
		return true, "已取消暂存全部改动"
	}
	return false, fmt.Sprintf("取消暂存失败: %s", strings.TrimSpace(stderr))
}

// pathspecs 把 status 条目还原为仓库路径：重命名条目 "old -> new"
// 拆成两个路径，被 C 风格引号包裹的路径去掉转义。
func pathspecs(entries []string) []string {
	var out []string
	for _, entry := range entries {
		for _, p := range strings.Split(entry, " -> ") {
			if p = unquotePath(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// unquotePath 还原 porcelain 对含引号 / 控制字符路径的 C 风格转义
// （"a\tb" → a<TAB>b，八进制 \nnn 是单字节而非 rune）。
func unquotePath(p string) string {
	if len(p) < 2 || p[0] != '"' || p[len(p)-1] != '"' {
		return p
	}
	body := p[1 : len(p)-1]
	var b []byte
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' || i+1 >= len(body) {
			b = append(b, c)
			continue
		}
		i++
		switch e := body[i]; e {
		case 'n':
			b = append(b, '\n')
		case 't':
			b = append(b, '\t')
		case 'r':
			b = append(b, '\r')
		case 'a':
			b = append(b, '\a')
		case 'b':
			b = append(b, '\b')
		case 'f':
			b = append(b, '\f')
		case 'v':
			b = append(b, '\v')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			if i+2 < len(body) {
				if v, err := strconv.ParseUint(body[i:i+3], 8, 8); err == nil {
					b = append(b, byte(v))
					i += 2
					continue
				}
			}
			b = append(b, '\\', e)
		default:
			b = append(b, e)
		}
	}
	return string(b)
}

func (s *Service) remoteHead(remote, branch string) string {
	ok, stdout, _ := s.runGit(false, "rev-parse", remote+"/"+branch)
	if !ok {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func (s *Service) headSubject() string {
	ok, stdout, _ := s.runGit(false, "log", "-1", "--pretty=format:%s")
	if !ok {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func (s *Service) countCommits(fromSHA, toSHA string) int {
	if toSHA != "" && fromSHA != "" {
		ok, stdout, _ := s.runGit(false, "rev-list", "--count", fromSHA+".."+toSHA)
		if n, err := strconv.Atoi(strings.TrimSpace(stdout)); ok && err == nil {
			return n
		}
	}
	return 0
}

func (s *Service) recordPush(remote, branch, fromSHA, toSHA string, commitCount int, commitMessage, message string, success bool) {
	if s.db == nil {
		return
	}
	s.db.RecordPush(remote, branch, fromSHA, toSHA, commitCount, commitMessage, message, success)
}

// validRemoteName 检查 remote 能作为 git push 的仓库参数原样传递：非空、
// 不以 - 开头（防选项注入）、不含 ..、空白或控制字符。
func validRemoteName(remote string) bool {
	if remote == "" || strings.HasPrefix(remote, "-") || strings.Contains(remote, "..") {
		return false
	}
	for _, r := range remote {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validBranchName 检查 branch 是普通分支名而不是选项或 refspec：只允许
// [A-Za-z0-9._/-]，拒绝 - 或 + 开头（选项 / 强推 refspec）、含 :、@{、..
// 或空白控制字符等。
func validBranchName(branch string) bool {
	if branch == "" || strings.HasPrefix(branch, "-") || strings.HasPrefix(branch, "+") ||
		strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") ||
		strings.HasSuffix(branch, ".") || strings.Contains(branch, "..") ||
		strings.Contains(branch, "@{") || strings.Contains(branch, "//") {
		return false
	}
	for _, r := range branch {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-', r == '/':
		default:
			return false
		}
	}
	return true
}

// Push 对齐 push：branch 为空用当前分支，成败都记录推送历史（db 注入时）。
// remote / branch 来自请求，先按字面量校验再放在 -- 之后，避免被当成选项
// 或 refspec（如 branch="--force"、"main:other"）。
func (s *Service) Push(remote, branch string, setUpstream bool) (bool, string) {
	if !validRemoteName(remote) {
		return false, fmt.Sprintf("远端名不合法: %q", remote)
	}
	if branch == "" {
		ok, stdout, stderr := s.runGit(true, "branch", "--show-current")
		if !ok {
			return false, fmt.Sprintf("获取当前分支失败: %s", stderr)
		}
		branch = strings.TrimSpace(stdout)
	}
	if !validBranchName(branch) {
		return false, fmt.Sprintf("分支名不合法: %q", branch)
	}
	fromSHA := s.remoteHead(remote, branch)
	commitMessage := s.headSubject()

	args := []string{"push"}
	if setUpstream {
		args = append(args, "-u")
	}
	args = append(args, "--", remote, branch)
	ok, _, stderr := s.runGit(true, args...)

	toSHA, commitCount := "", 0
	if ok {
		toSHA = s.remoteHead(remote, branch)
		commitCount = s.countCommits(fromSHA, toSHA)
		message := fmt.Sprintf("推送成功到 %s/%s", remote, branch)
		s.recordPush(remote, branch, fromSHA, toSHA, commitCount, commitMessage, message, true)
		return true, message
	}
	message := fmt.Sprintf("推送失败: %s", stderr)
	s.recordPush(remote, branch, fromSHA, toSHA, 0, commitMessage, message, false)
	return false, message
}

// PublishSystem 对齐 publish_system：check_status → add → commit → push。
func (s *Service) PublishSystem(commitMessage string) map[string]any {
	if !s.IsGitRepo() {
		return map[string]any{
			"success": false,
			"steps":   map[string]any{},
			"message": "当前目录不是有效的 git 仓库",
		}
	}
	steps := map[string]any{}

	status := s.GetStatus()
	steps["check_status"] = status
	if status["success"] != true {
		return map[string]any{"success": false, "steps": steps, "message": status["message"]}
	}
	if status["has_changes"] != true {
		return map[string]any{"success": false, "steps": steps, "message": "没有需要发布的改动"}
	}

	// add + commit 在同一把写锁里完成，与并发的 CommitChanges 互斥；
	// 推送不抢 index.lock，放在锁外
	var addOK, commitOK bool
	var addMsg, commitMsg string
	func() {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		addOK, addMsg = s.addAll()
		if !addOK {
			return
		}
		commitOK, _, commitMsg = s.commit(commitMessage)
	}()
	steps["add"] = map[string]any{"success": addOK, "message": addMsg}
	if !addOK {
		return map[string]any{"success": false, "steps": steps, "message": addMsg}
	}

	steps["commit"] = map[string]any{"success": commitOK, "message": commitMsg}
	if !commitOK {
		return map[string]any{"success": false, "steps": steps, "message": commitMsg}
	}

	pushOK, pushMsg := s.Push("origin", "", false)
	steps["push"] = map[string]any{"success": pushOK, "message": pushMsg}
	if !pushOK {
		return map[string]any{
			"success": false, "steps": steps,
			"message": fmt.Sprintf("推送失败: %s", pushMsg),
		}
	}
	return map[string]any{
		"success": true, "steps": steps,
		"message": "系统发布成功，GitHub Actions 将自动构建站点",
	}
}

// CommitItem 是 get_recent_commits 的单条记录。
type CommitItem struct {
	Hash    string `json:"hash"`
	Author  string `json:"author"`
	Email   string `json:"email"`
	Date    string `json:"date"`
	Refs    string `json:"refs"`
	Message string `json:"message"`
	Stats   struct {
		Files      int `json:"files"`
		Insertions int `json:"insertions"`
		Deletions  int `json:"deletions"`
	} `json:"stats"`
}

// GetRecentCommits 对齐 get_recent_commits：单次 git log（%H|%an|%ae|%ad|%d|%s
// + --numstat）解析，count 钳制 [1,50]。
func (s *Service) GetRecentCommits(count int) map[string]any {
	if count < 1 {
		count = 10
	}
	if count > 50 {
		count = 50
	}
	if !s.IsGitRepo() {
		return map[string]any{
			"success": false,
			"commits": []CommitItem{},
			"message": "当前目录不是有效的 git 仓库",
		}
	}
	ok, stdout, stderr := s.runGit(true, "log",
		fmt.Sprintf("-%d", count),
		"--pretty=format:%H|%an|%ae|%ad|%d|%s",
		"--date=iso",
		"--numstat",
	)
	if !ok {
		return map[string]any{
			"success": false,
			"commits": []CommitItem{},
			"message": fmt.Sprintf("获取提交记录失败: %s", stderr),
		}
	}

	commits := []CommitItem{}
	var current *CommitItem
	for _, line := range strings.Split(stdout, "\n") {
		stripped := strings.TrimSpace(line)

		// numstat 行: <ins>\t<del>\t<path>
		if current != nil && strings.Contains(stripped, "\t") && !strings.HasSuffix(stripped, "|") {
			parts := strings.Split(stripped, "\t")
			if len(parts) >= 3 {
				current.Stats.Files++
				if n, err := strconv.Atoi(strings.TrimLeft(parts[0], "-")); err == nil {
					current.Stats.Insertions += n
				}
				if n, err := strconv.Atoi(strings.TrimLeft(parts[1], "-")); err == nil {
					current.Stats.Deletions += n
				}
				continue
			}
		}

		// 提交行（message 可能含 |，只切前 5 个）
		if strings.Contains(stripped, "|") && !strings.HasPrefix(stripped, "\t") {
			fields := strings.SplitN(stripped, "|", 6)
			if len(fields) >= 6 {
				if current != nil {
					commits = append(commits, *current)
				}
				refs := strings.Trim(strings.TrimSpace(fields[4]), "()")
				current = &CommitItem{
					Hash:    fields[0],
					Author:  fields[1],
					Email:   fields[2],
					Date:    fields[3],
					Refs:    refs,
					Message: fields[5],
				}
				continue
			}
		}
	}
	if current != nil {
		commits = append(commits, *current)
	}
	return map[string]any{
		"success": true,
		"commits": commits,
		"message": fmt.Sprintf("成功获取 %d 条提交记录", len(commits)),
	}
}
