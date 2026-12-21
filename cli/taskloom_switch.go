package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/service"
)

func confirmTaskloom(out io.Writer, flags *setupFlags, old string, before map[string]string, next string, after map[string]string) error {
	if flags.switchFrom != "" && flags.switchFrom != old {
		return errors.New("current Taskloom Agent does not match --switch-taskloom-from")
	}
	if old == next && before["tenant"] == after["tenant"] && before["baseUrl"] == after["baseUrl"] {
		// A credential refresh preserves the local choice. A new account defaults to ask.
		if before["policy"] != "" && after != nil {
			after["policy"] = before["policy"]
		}
		return nil
	}
	fmt.Fprintf(out, "Taskloom account change: %q (%q, %q) → %q (%q, %q). Only this connection will be updated.\n", old, before["tenant"], before["baseUrl"], next, after["tenant"], after["baseUrl"])
	if flags.switchFrom == old && old != "" {
		return nil
	}
	if !flags.nonInteract && old != "" {
		// stdin may carry the credential, so read confirmation only from the terminal.
		if tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
			defer tty.Close()
			fmt.Fprintf(tty, "输入当前 Agent ID %q 确认切换，直接回车取消：", old)
			line, err := bufio.NewReader(tty).ReadString('\n')
			if err == nil && strings.TrimSpace(line) == old {
				return nil
			}
		}
	}
	return fmt.Errorf("Taskloom switch not confirmed, existing connection unchanged (use --switch-taskloom-from %q to confirm)", old)
}

func reloadTaskloom(ctx context.Context, out io.Writer, paths config.Paths, agent, tenant string, expectedStarts int) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// The default launchd label is shared across homes. Never restart someone
	// else's installation when setting up a separate home.
	if filepath.Clean(paths.Home) != filepath.Join(home, ".agentdock") {
		fmt.Fprintln(out, "Taskloom saved in a custom home. Restart that instance manually.")
		return nil
	}
	mgr, err := newServiceManager()
	if err != nil {
		return err
	}
	st, err := mgr.Status(ctx)
	if err != nil {
		return err
	}
	if st.State != service.StateRunning {
		fmt.Fprintln(out, "Taskloom saved. No running service was restarted.")
		return nil
	}

	return restartAndVerify(ctx, out, mgr, filepath.Join(paths.LogDir, "service.err.log"), st.PID, agent, tenant, expectedStarts)
}

// AgentKit logs this marker only after /me, the initial cursor and inbox
// have succeeded. Ignore all log records from the previous run.
func restartAndVerify(ctx context.Context, out io.Writer, mgr service.ServiceManager, path string, oldPID int, agent, tenant string, expectedStarts int) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("Taskloom configuration saved, cannot monitor service: %w", err)
	}
	defer f.Close()
	if _, err = f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	if err = mgr.Restart(ctx); err != nil {
		return fmt.Errorf("Taskloom configuration saved, restart failed: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	r := bufio.NewReader(f)
	marker := fmt.Sprintf("msg=\"taskloom platform started\" agent=%s tenant=%s", agent, tenant)
	var pending string
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("Taskloom saved but startup as %q was not confirmed, check %s: %w", agent, path, ctx.Err())
		case <-ticker.C:
			for ctx.Err() == nil {
				line, readErr := r.ReadString('\n')
				pending += line
				if readErr == io.EOF {
					break
				}
				if readErr != nil {
					return readErr
				}
				match := strings.HasSuffix(strings.TrimSpace(pending), marker)
				pending = ""
				if match {
					expectedStarts--
					if expectedStarts > 0 {
						continue
					}
					st, err := mgr.Status(ctx)
					if err != nil {
						return err
					}
					if st.State != service.StateRunning || st.PID == oldPID || st.PID <= 0 {
						return errors.New("Taskloom restart did not yield a new running service")
					}
					fmt.Fprintf(out, "AgentDock restarted (pid %d). Taskloom connected as %s in %s.\n", st.PID, agent, tenant)
					return nil
				}
			}
		}
	}
}
