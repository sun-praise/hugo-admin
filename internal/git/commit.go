package git

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var (
	// errNotGitRepo 表示 HugoRoot 不是 git 仓库。
	errNotGitRepo = errors.New("当前目录不是有效的 git 仓库")

	// ErrNothingToCommit 表示工作区（或指定路径）没有可提交的改动。
	ErrNothingToCommit = errors.New("没有需要提交的改动")

	// ErrInvalidPath 表示调用方传入的路径不合法（越界、指向 .git、带通配符等）。
	ErrInvalidPath = errors.New("路径不合法")
)

// DiffOptions 是 Diff 的参数。
type DiffOptions struct {
	Staged   bool     // true：已暂存改动（--cached）；false：工作区相对暂存区
	StatOnly bool     // true：只返回 --stat 摘要
	Paths    []string // 限定路径（相对仓库根），空 = 整个仓库
}

// CommitFile 是一次提交里改动的单个文件。
type CommitFile struct {
	Status string `json:"status"` // A=新增 M=修改 D=删除 R*=重命名
	Path   string `json:"path"`   // 重命名时取新路径
}

// CommitResult 是 CommitChanges 的结果。
type CommitResult struct {
	Hash    string       `json:"hash"`
	Branch  string       `json:"branch,omitempty"` // detached HEAD 时为空
	Subject string       `json:"subject"`          // 提交信息首行
	Files   []CommitFile `json:"files"`
}

// CurrentBranch 返回当前分支名；detached HEAD 时返回空串。
func (s *Service) CurrentBranch() string {
	ok, stdout, _ := s.runGit(false, "branch", "--show-current")
	if !ok {
		return ""
	}
	return strings.TrimSpace(stdout)
}

// Diff 返回改动文本。固定 --no-ext-diff --no-textconv：输出始终是 git 自己
// 的补丁，不执行仓库配置的外部 diff / 文本转换程序。
func (s *Service) Diff(opts DiffOptions) (string, error) {
	if !s.IsGitRepo() {
		return "", errNotGitRepo
	}
	paths, err := cleanRepoPaths(opts.Paths)
	if err != nil {
		return "", err
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--ignore-submodules=dirty"}
	if opts.Staged {
		args = append(args, "--cached")
	}
	if opts.StatOnly {
		args = append(args, "--stat")
	}
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}
	ok, stdout, stderr := s.runGit(true, args...)
	if !ok {
		return "", fmt.Errorf("获取 diff 失败: %s", strings.TrimSpace(stderr))
	}
	return stdout, nil
}

// CommitChanges 暂存并提交。paths 为空 = 暂存全部改动（git add -A，与
// PublishSystem 一致）；否则只提交指定路径（git commit --only），其余已
// 暂存内容保持原样。没有可提交的改动时返回 ErrNothingToCommit。
//
// 带 paths 时先把这些路径加入暂存区再提交：若提交本身失败（如 pre-commit
// 钩子不通过），这些路径会留在暂存区且不回滚，与 git 自身行为一致。
func (s *Service) CommitChanges(message string, paths []string) (CommitResult, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return CommitResult{}, errors.New("提交信息不能为空")
	}
	if !s.IsGitRepo() {
		return CommitResult{}, errNotGitRepo
	}
	paths, err := cleanRepoPaths(paths)
	if err != nil {
		return CommitResult{}, err
	}

	// add 与 commit 都要抢 index.lock：进程内串行化，避免并发调用互相失败
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if len(paths) == 0 {
		ok, _, stderr := s.runGit(true, "add", "-A")
		if !ok {
			return CommitResult{}, fmt.Errorf("添加文件失败: %s", strings.TrimSpace(stderr))
		}
		ok, out, stderr := s.runGit(true, "commit", "-m", message)
		if !ok {
			return CommitResult{}, commitError(out, stderr)
		}
	} else {
		ok, _, stderr := s.runGit(true, append([]string{"add", "--"}, paths...)...)
		if !ok {
			return CommitResult{}, fmt.Errorf("添加文件失败: %s", strings.TrimSpace(stderr))
		}
		ok, out, stderr := s.runGit(true, append([]string{"commit", "--only", "-m", message, "--"}, paths...)...)
		if !ok {
			return CommitResult{}, commitError(out, stderr)
		}
	}

	hash, err := s.headHash()
	if err != nil {
		return CommitResult{}, err
	}
	files, err := s.headFiles()
	if err != nil {
		return CommitResult{}, err
	}
	return CommitResult{
		Hash:    hash,
		Branch:  s.CurrentBranch(),
		Subject: strings.Split(message, "\n")[0],
		Files:   files,
	}, nil
}

// commitError 把 git commit 的失败输出转成错误；"nothing to commit" 归一为
// ErrNothingToCommit（其余失败原样带出 stderr，供调用方转述）。
func commitError(stdout, stderr string) error {
	if strings.Contains(stdout, "nothing to commit") || strings.Contains(stderr, "nothing to commit") {
		return ErrNothingToCommit
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("提交失败: %s", msg)
	}
	return fmt.Errorf("提交失败: %s", strings.TrimSpace(stdout))
}

func (s *Service) headHash() (string, error) {
	ok, stdout, stderr := s.runGit(true, "rev-parse", "HEAD")
	if !ok {
		return "", fmt.Errorf("获取提交 hash 失败: %s", strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(stdout), nil
}

// headFiles 列出 HEAD 这次提交改动的文件。--root 让根提交（没有父节点）
// 也能列出来；-z --no-renames 让输出是 NUL 分隔的 status/path 对，路径原样
// 输出——含空格或中文（core.quotePath 默认转义）都不会被切断或编码。
func (s *Service) headFiles() ([]CommitFile, error) {
	ok, stdout, stderr := s.runGit(true, "diff-tree", "--no-commit-id", "--name-status", "-r", "--root", "--no-renames", "-z", "HEAD")
	if !ok {
		return nil, fmt.Errorf("获取提交文件列表失败: %s", strings.TrimSpace(stderr))
	}
	files := []CommitFile{}
	fields := strings.Split(stdout, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i] == "" {
			continue
		}
		files = append(files, CommitFile{Status: fields[i], Path: fields[i+1]})
	}
	return files, nil
}

// cleanRepoPaths 校验并规范化调用方给出的仓库相对路径：
//
//   - 拒绝空串、绝对路径、越界（..）与指向仓库根本身的 "."
//   - 拒绝 .git 内部（仓库元数据不是内容）
//   - 拒绝以 - 或 : 开头、含 * ? [ 的路径：git 会把它们当作选项或
//     pathspec 通配/魔法，这里只要字面路径
//
// 返回去重后的规范路径；入参为空返回 nil。
func cleanRepoPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(filepath.ToSlash(raw))
		clean := path.Clean(p)
		var why string
		switch {
		case p == "", path.IsAbs(p):
			why = "必须是仓库相对路径"
		case clean == "." || clean == ".." || strings.HasPrefix(clean, "../"):
			why = "越界或指向仓库根"
		case clean == ".git" || strings.HasPrefix(clean, ".git/"):
			why = "不允许操作 .git 内部"
		case strings.HasPrefix(clean, "-") || strings.HasPrefix(clean, ":") || strings.ContainsAny(clean, "*?["):
			why = "不允许以 - 或 : 开头、含通配符"
		}
		if why != "" {
			return nil, fmt.Errorf("%w: %q: %s", ErrInvalidPath, raw, why)
		}
		if !slices.Contains(out, clean) {
			out = append(out, clean)
		}
	}
	return out, nil
}
