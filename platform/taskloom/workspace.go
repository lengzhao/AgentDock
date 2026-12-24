package taskloom

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lengzhao/agentkit/cap/workspace"
	"github.com/lengzhao/agentkit/runtime/rctx"
	"github.com/lengzhao/pluginkit"
)

var _ workspace.DefaultDirectoryResolver = (*agentWorkspace)(nil)

const WorkspaceKind = "agentdock/taskloom-workspace"

type workspaceConfig struct {
	Accounts []connection `json:"accounts"`
	Home     string       `json:"home"`
}
type workspaceDeps struct {
	Base workspace.Layout `json:"base"`
}
type agentWorkspace struct {
	workspace.Layout
	home, primary string
	accounts      map[string]*accountWorkspace
}

func init() { pluginkit.Register(WorkspaceKind, newWorkspace) }
func newWorkspace(cfg workspaceConfig, d workspaceDeps) (workspace.Service, error) {
	if len(cfg.Accounts) == 0 || !filepath.IsAbs(cfg.Home) {
		return nil, errors.New("invalid Taskloom workspace configuration")
	}
	w := &agentWorkspace{Layout: d.Base, home: cfg.Home, accounts: map[string]*accountWorkspace{}}
	for _, p := range cfg.Accounts {
		if !segment(p.Key) || !segment(p.Subject) || w.accounts[p.Key] != nil {
			return nil, errors.New("invalid Taskloom workspace connection")
		}
		w.accounts[p.Key] = &accountWorkspace{connection: p}
		if w.primary == "" || p.Key == "taskloom" {
			w.primary = namespace(p.Base, p.Tenant)
		}
	}
	return w, nil
}
func segment(s string) bool {
	return filepath.IsLocal(s) && s != "." && !strings.ContainsAny(s, "/\\\x00")
}

func (w *agentWorkspace) DefaultWorkingDirectory(ctx context.Context) (string, error) {
	if rctx.RouteRefFromContext(ctx).Platform == "taskloom" {
		return w.directory(ctx)
	}
	if d, ok := w.Layout.(workspace.DefaultDirectoryResolver); ok {
		return d.DefaultWorkingDirectory(ctx)
	}
	return "", nil
}

const workspaceRules = `## Taskloom 工作目录规范

当前目录是个人工作空间。在 work/ 下按任务 ID 创建或复用独立目录，并行修改同一仓库时使用独立 Git worktree。不要修改根目录的 AGENTS.md 或 CLAUDE.md。长期经验可保存在 memory/ 下。
`

func syncWorkspace(root, subject, prompt string) (string, error) {
	if !segment(subject) {
		return "", errors.New("invalid Taskloom subject")
	}
	dir := filepath.Join(root, "agents", subject)
	for _, path := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "memory"), filepath.Join(dir, "skills"), filepath.Join(dir, "work")} {
		if err := ensureDirectory(path); err != nil {
			return "", err
		}
	}
	body := roleText(prompt)
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		if err := writeRole(filepath.Join(dir, name), body); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func ensureDirectory(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected real directory: %s", dir)
	}
	return nil
}

func writeRole(path, body string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("invalid role file: %s", path)
		}
		old, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(old) == body {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".role-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(body)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func roleText(prompt string) string {
	if prompt == "" {
		return workspaceRules
	}
	return prompt + "\n\n" + workspaceRules
}
