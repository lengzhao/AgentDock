package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/platform"
	"github.com/lengzhao/AgentDock/platform/taskloom"
)

// Select by immutable subject; migrate only when the stored identity matches.
// No discovery or credential writes take place while holding the config lock.
func setupAccount(ctx context.Context, out io.Writer, cfg config.Config, f *setupFlags, store credentials.Store) error {
	if f.instance != "" || f.restartTaskloom || f.switchFrom != "" || f.userMCP || f.platformKind != "" && f.platformKind != "taskloom" {
		return errors.New("configure the Taskloom account separately from platform switches")
	}
	effective, err := cfg.Effective()
	if err != nil {
		return err
	}
	current := effective.MCP["taskloom"]
	base := strings.TrimRight(strings.TrimSpace(f.taskloomURL), "/")
	if base == "" {
		base = strings.TrimSuffix(current.URL, "/mcp")
	}
	if base == "" {
		base = taskloom.DefaultBaseURL
	}
	if err := (config.MCPServer{URL: base + "/mcp"}).ValidateURL(); err != nil {
		return err
	}
	if current.URL != "" && current.URL != base+"/mcp" {
		return errors.New("account endpoint differs from personal MCP; use a separate home")
	}
	resolver := credentials.NewResolver(store, os.LookupEnv)
	fmt.Fprintln(out, "Taskloom API:", base)
	var secret string
	ref := current.Secret
	if ref != "" && !f.secretStdin {
		secret, err = resolver.Resolve(ctx, ref)
	} else {
		if f.nonInteract && !f.secretStdin {
			return errors.New("provide a personal key via --app-secret-stdin")
		}
		secret, err = promptSecretFrom(f.input, out, "Personal Taskloom credential (hidden): ")
		secret = strings.TrimSpace(strings.TrimPrefix(secret, "Bearer "))
		ref = ""
	}
	if err != nil || secret == "" {
		return errors.New("personal credential unavailable")
	}
	viewer, agents, err := taskloom.NewAccount(base, secret).Discover(ctx)
	if err != nil {
		return err
	}
	active := map[string]bool{}
	fmt.Fprintf(out, "Taskloom user %s (%s)\n", viewer.Subject, viewer.Tenant)
	for i, a := range agents {
		fmt.Fprintf(out, "%d. %q %s active=%t\n", i+1, a.Name, a.Subject, a.Active)
		active[a.Subject] = a.Active
	}
	fmt.Fprint(out, "Executors:")
	for _, a := range cfg.Agents {
		fmt.Fprint(out, " ", a.ID)
	}
	fmt.Fprintln(out)
	selected := map[string]config.Platform{}
	var order []string
	// Preserve an existing instance literally named "default" during migration.
	instanceName := func(name string) string {
		if name == "default" {
			return ""
		}
		return name
	}
	bind := func(name, id, target string) error {
		if !active[id] || name != "" && !config.ValidTaskloomInstance(name) {
			return errors.New("select an active subject and valid instance")
		}
		if target != "" {
			if _, ok := cfg.Agent(target); !ok {
				return fmt.Errorf("unknown executor %q", target)
			}
		}
		st := map[string]string{"instance": name, "subject": id, "tenant": viewer.Tenant, "policy": "server"}
		p := config.Platform{Kind: "taskloom", Settings: st}
		key := p.ConnectionKey()
		if _, dup := selected[key]; dup {
			return fmt.Errorf("duplicate selection %s", key)
		}
		if old, ok := effective.Connection(key); ok {
			if old.Kind != "taskloom" || old.Settings["baseUrl"] != base || old.Settings["tenant"] != "" && old.Settings["tenant"] != viewer.Tenant {
				return fmt.Errorf("%s belongs to another account", key)
			}
			prev := old.Settings["subject"]
			if prev == "" {
				if !f.migrate {
					return fmt.Errorf("%s is static; use --taskloom-migrate", key)
				}
				prev, err = resolver.Resolve(ctx, old.References()["id"])
				if err != nil {
					return errors.New("cannot resolve existing Agent ID")
				}
			}
			if prev != id {
				return fmt.Errorf("%s belongs to another subject", key)
			}
			st["policy"] = old.TaskloomPolicy()
			st["owners"] = old.Settings["owners"]
			if target == "" {
				target = old.Settings["agentId"]
			}
		}
		st["agentId"] = target
		selected[key] = p
		order = append(order, key)
		return nil
	}
	selections := f.bindings
	if len(selections) == 0 && !f.migrate && !f.nonInteract {
		fmt.Fprintln(out, "Enter instance:number:executor per line (default for unnamed); blank line to finish.")
		scanner := bufio.NewScanner(f.input)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				break
			}
			fields := strings.Split(line, ":")
			if len(fields) != 3 {
				return errors.New("expected instance:number:executor")
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil || n < 1 || n > len(agents) || fields[0] == "" {
				return errors.New("invalid Agent number")
			}
			if err := bind(instanceName(fields[0]), agents[n-1].Subject, fields[2]); err != nil {
				return err
			}
		}
		if err := scanner.Err(); err != nil {
			return err
		}
	}
	for _, selection := range selections {
		left, target, _ := strings.Cut(selection, "=")
		name, id, ok := strings.Cut(left, ":")
		if !ok || name == "" {
			return errors.New("expected instance:subject=executor")
		}
		if err := bind(instanceName(name), id, target); err != nil {
			return err
		}
	}
	if f.migrate && len(selections) == 0 {
		for _, p := range effective.Platforms {
			if p.Kind != "taskloom" || p.DynamicTaskloom() || p.Settings["baseUrl"] != base {
				continue
			}
			id, e := resolver.Resolve(ctx, p.References()["id"])
			if e != nil {
				return errors.New("cannot resolve existing Agent ID")
			}
			if e = bind(p.Settings["instance"], id, p.Settings["agentId"]); e != nil {
				return e
			}
		}
	}
	// Preflight the complete set, including unselected dynamic connections,
	// before storing a replacement key or changing the local config.
	for _, old := range effective.Platforms {
		if !old.DynamicTaskloom() {
			continue
		}
		_, known := active[old.Settings["subject"]]
		if !known || old.Settings["tenant"] != "" && old.Settings["tenant"] != viewer.Tenant {
			return fmt.Errorf("account does not own %s", old.ConnectionKey())
		}
		if !active[old.Settings["subject"]] {
			fmt.Fprintf(out, "Keeping inactive binding %s offline\n", old.ConnectionKey())
		}
	}
	if ref == "" {
		saved, e := platform.SaveLogin(ctx, store, cfg.InstallID, "mcp.taskloom", platform.LoginResult{Credentials: map[string]string{"id": viewer.Subject, "secret": secret}})
		if e != nil {
			return e
		}
		ref = saved.References["secret"]
	}
	_, err = config.Update(ctx, rootEnv.paths.ConfigFile, func(latest *config.Config) error {
		if !reflect.DeepEqual(*latest, cfg) {
			return errors.New("configuration changed during setup; retry")
		}
		latest.Taskloom = &config.TaskloomAccount{BaseURL: base, Credential: ref}
		delete(latest.MCP, "taskloom")
		for _, key := range order {
			latest.UpsertPlatform(selected[key])
		}
		return nil
	})
	if err == nil {
		fmt.Fprintf(out, "Saved Taskloom account and %d bindings. Restart AgentDock to apply. Existing Agent credentials were not revoked.\n", len(selected))
	}
	return err
}
