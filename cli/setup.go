package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/lengzhao/AgentDock/agent"
	"github.com/lengzhao/AgentDock/assembly"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/platform"
	"github.com/lengzhao/AgentDock/platform/taskloom"
	"github.com/lengzhao/AgentDock/setup"
)

type setupFlags struct {
	account, migrate bool
	bindings         []string
	userMCP          bool
	input            io.Reader
	agentIDs         []string
	platformKind     string
	authPlugin       string
	appID            string
	secretStdin      bool
	allowFrom        string
	nonInteract      bool
	noAddons         bool
	tenantBrand      string
	taskloomURL      string
	taskloomOwns     string
	instance         string
	switchFrom       string
	restartTaskloom  bool
	verifiedAgent    string
	verifiedTenant   string
	expectedStarts   int
}

func newSetupCmd() *cobra.Command {
	flags := &setupFlags{}
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Guided configuration: choose agents, connect the platform, store credentials",
		Long: `Guided configuration.

Progress is saved after every step, so cancelling or re-running resumes where it
stopped and never registers a second platform application. Secrets are written to
the OS credential store and verified by reading them back; config.yaml only ever
holds references.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSetup(cmd, flags)
		},
	}
	f := cmd.Flags()
	f.StringSliceVar(&flags.agentIDs, "agent", nil, "agent adapter ids to enable (repeatable), e.g. claude,codex,cursor")
	f.StringVar(&flags.platformKind, "platform", "", "platform: lark, feishu, weixin, taskloom (default: existing platform or lark)")
	f.StringVar(&flags.authPlugin, "platform-auth", "", "registered platform authentication plugin kind")
	f.StringVar(&flags.appID, "app-id", "", "existing platform app id (skips catalog selection for the platform)")
	// A boolean, not a string: a string flag would let the secret be typed into
	// argv, where `ps` exposes it (SEC-02).
	f.BoolVar(&flags.secretStdin, "app-secret-stdin", false, "read the app secret from stdin instead of prompting")
	f.StringVar(&flags.allowFrom, "allow-from", "", "comma-separated open_id allowlist for inbound messages")
	f.BoolVar(&flags.nonInteract, "non-interactive", false, "never prompt; fail when a required value is missing")
	f.StringVar(&flags.tenantBrand, "tenant-brand", "", "confirmation page edition: feishu (China) or lark (international); defaults to --platform")
	f.BoolVar(&flags.noAddons, "no-addons", false, "do not prefill scopes/events on the registration page; configure them manually")
	f.BoolVar(&flags.account, "taskloom-account", false, "discover owned Agents using one personal credential")
	f.BoolVar(&flags.migrate, "taskloom-migrate", false, "convert matching static Taskloom instances to renewable credentials")
	f.StringArrayVar(&flags.bindings, "taskloom-bind", nil, "bind instance:subject=executor (repeatable, default for unnamed)")
	f.BoolVar(&flags.userMCP, "taskloom-user-mcp", false, "configure the owner chat MCP using a Taskloom personal credential")
	f.StringVar(&flags.taskloomURL, "taskloom-url", "", "taskloom: API root (default http://127.0.0.1:8899/v1)")
	f.StringVar(&flags.instance, "taskloom-instance", "", "additional Taskloom connection name")
	f.StringVar(&flags.switchFrom, "switch-taskloom-from", "", "confirm replacement of this exact current Taskloom Agent ID")
	f.BoolVar(&flags.restartTaskloom, "restart-taskloom", false, "reload a running local service after Taskloom setup and verify its Agent")
	f.StringVar(&flags.taskloomOwns, "taskloom-owners", "", "taskloom: comma-separated Taskloom users who may wake the agent by ownership or delegation to their own agent (required)")
	return cmd
}

func runSetup(cmd *cobra.Command, flags *setupFlags) error {
	if (flags.instance != "" || flags.switchFrom != "" || flags.restartTaskloom) && flags.platformKind != config.TaskloomKind {
		return errors.New("Taskloom switches require --platform taskloom")
	}
	flags.input = cmd.InOrStdin()
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	paths := rootEnv.paths
	if err := paths.EnsureDirs(); err != nil {
		return err
	}
	state, err := setup.LoadState(paths)
	if err != nil {
		return err
	}
	store, err := rootEnv.store()
	if err != nil {
		return err
	}

	if state.PendingPlatform {
		fmt.Fprintf(out, "A previous registration attempt (%s) was interrupted.\n", displayOr(state.PendingAppID, "no app id recorded"))
		fmt.Fprintf(out, "Check the developer console first: if an app was created, use it with --app-id instead of creating another.\n\n")
	}

	// An install that already has a valid config must not be silently rewritten.
	cfg, loadErr := config.Load(paths.ConfigFile)
	if flags.account || flags.migrate || len(flags.bindings) > 0 || (flags.platformKind == "taskloom" && flags.instance == "" && flags.taskloomOwns == "" && !flags.nonInteract && !flags.secretStdin && flags.switchFrom == "" && !flags.restartTaskloom) {
		if loadErr != nil {
			return loadErr
		}
		return setupAccount(ctx, out, cfg, flags, store)
	}
	if flags.userMCP {
		if cfg.Taskloom != nil {
			return errors.New("use --taskloom-account --app-secret-stdin to rotate the personal key")
		}
		if loadErr != nil {
			return loadErr
		}
		if flags.platformKind != "" || flags.instance != "" {
			return errors.New("configure personal MCP separately from platform login")
		}
		base := strings.TrimRight(strings.TrimSpace(flags.taskloomURL), "/")
		if base == "" && strings.HasSuffix(cfg.MCP[config.TaskloomKind].URL, "/mcp") {
			base = strings.TrimSuffix(cfg.MCP[config.TaskloomKind].URL, "/mcp")
		}
		if base == "" {
			base = taskloom.DefaultBaseURL
		}
		if cfg.MCP == nil {
			cfg.MCP = map[string]config.MCPServer{}
		}
		server := config.MCPServer{URL: base + "/mcp"}
		if err := server.ValidateURL(); err != nil {
			return err
		}
		fmt.Fprintf(out, "Taskloom API: %s\n", base)
		value, err := readAppSecret(out, flags)
		if err != nil {
			return err
		}
		value = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(value), "Bearer "))
		if value == "" {
			return errors.New("empty personal credential")
		}
		viewer, err := taskloom.Me(ctx, nil, base, value)
		if err != nil {
			return err
		}
		if viewer.Kind != "human" || viewer.Subject == "" {
			return errors.New("Taskloom MCP requires a human credential")
		}
		saved, err := platform.SaveLogin(ctx, store, cfg.InstallID, "mcp.taskloom", platform.LoginResult{Credentials: map[string]string{"id": viewer.Subject, "secret": value}})
		if err != nil {
			return err
		}
		server.Secret = saved.References["secret"]
		cfg.MCP["taskloom"] = server
		if err := config.Save(paths.ConfigFile, cfg); err != nil {
			return err
		}
		fmt.Fprintln(out, "Personal Taskloom MCP saved. Restart AgentDock to apply.")
		return nil
	}
	switch {
	case loadErr == nil:
		fmt.Fprintf(out, "Found existing configuration at %s (default agent: %s).\n", paths.ConfigFile, cfg.Runtime.DefaultAgent)
	case errors.Is(loadErr, config.ErrNotConfigured):
		cfg = config.Default()
	default:
		return fmt.Errorf("existing configuration is invalid, refusing to overwrite: %w", loadErr)
	}

	// Step 1: agents.
	if err := stepAgents(ctx, out, &cfg, flags); err != nil {
		return err
	}
	if err := state.MarkDone(paths, setup.StepAgents); err != nil {
		return err
	}

	// Step 2: platform application and credential storage.
	if err := stepPlatform(ctx, out, &cfg, flags, store, &state); err != nil {
		return err
	}
	if err := state.MarkDone(paths, setup.StepPlatform); err != nil {
		return err
	}

	// Persist config only after the credentials are readable, so a config file
	// never refers to a credential that does not exist.
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote %s (no secrets in the file; values are in the credential store).\n", paths.ConfigFile)
	if flags.restartTaskloom {
		return reloadTaskloom(ctx, out, paths, flags.verifiedAgent, flags.verifiedTenant, flags.expectedStarts)
	}
	tryAutoBindApplicationOwner(ctx, out, cfg, credentials.NewResolver(store, os.LookupEnv))
	state, err = setup.LoadState(paths)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "\nNext steps:\n")
	fmt.Fprintf(out, "  agentdock run                 # foreground, verify the connection\n")
	target := flags.platformKind
	if target == "" {
		target = cfg.PrimaryKind
	}
	if target == config.TaskloomKind {
		fmt.Fprintln(out, "  agentdock doctor              # check credential references")
	} else {
		fmt.Fprintf(out, "  agentdock verify --platform %s  # verify the selected platform\n", target)
	}
	fmt.Fprintf(out, "  agentdock service install     # run in the background\n")
	if len(cfg.Connections()) > 1 {
		fmt.Fprintln(out, "  agentdock service restart     # reload all configured platforms if already installed")
	}
	if next := state.NextStep(); next != "" {
		fmt.Fprintf(out, "\nRemaining setup steps: %s\n", strings.Join(remainingSteps(state), ", "))
	}
	return nil
}

func remainingSteps(state setup.State) []string {
	var out []string
	for _, step := range setup.Order {
		if !state.Done(step) {
			out = append(out, string(step))
		}
	}
	return out
}

func stepAgents(ctx context.Context, out io.Writer, cfg *config.Config, flags *setupFlags) error {
	ids := flags.agentIDs
	if len(ids) == 0 && len(cfg.Agents) > 0 {
		fmt.Fprintf(out, "Keeping %d configured agent(s), default %s.\n", len(cfg.Agents), cfg.Runtime.DefaultAgent)
		return nil
	}
	if len(ids) == 0 {
		ids = []string{"claude", "codex"}
		if flags.nonInteract {
			return fmt.Errorf("--agent is required with --non-interactive")
		}
		fmt.Fprintf(out, "No --agent given; defaulting to %s.\n", strings.Join(ids, ", "))
	}

	agents := make([]config.Agent, 0, len(ids))
	for _, id := range ids {
		resolved, err := agent.Resolve(id)
		if err != nil {
			return err
		}
		agents = append(agents, resolved)
	}
	cfg.Agents = agents
	cfg.Runtime.DefaultAgent = agents[0].ID
	fmt.Fprintf(out, "Agents: %s (default %s)\n", strings.Join(ids, ", "), cfg.Runtime.DefaultAgent)

	// Detect now so a typo or a missing CLI surfaces here rather than at first
	// message. Detection cannot prove a login, so it only warns.
	infos := agent.Detect(ctx, *cfg, 10*time.Second)
	usable := 0
	for _, info := range infos {
		if info.State == agent.StateReady || info.State == agent.StateUnknown {
			usable++
		}
		line := fmt.Sprintf("  %-8s %s", info.State, info.ID)
		if info.Path != "" {
			line += " (" + info.Path + ")"
		}
		if info.Version != "" {
			line += " " + info.Version
		}
		if info.Detail != "" {
			line += " — " + info.Detail
		}
		fmt.Fprintln(out, line)
	}
	if usable == 0 {
		return fmt.Errorf("%w: none of %s resolved; install one or pass a different --agent", agent.ErrNoUsableAgent, strings.Join(ids, ", "))
	}
	loginSteps := make([]string, 0, len(infos))
	for _, info := range infos {
		loginSteps = append(loginSteps, fmt.Sprintf("  %s: %s", info.ID, agent.LoginHint(info.ID)))
	}
	fmt.Fprintf(out, "Log in to each agent in this terminal before using it:\n%s\n", strings.Join(loginSteps, "\n"))
	return nil
}

func stepPlatform(ctx context.Context, out io.Writer, cfg *config.Config, flags *setupFlags, store credentials.Store, state *setup.State) error {
	kind := flags.platformKind
	if kind == "" {
		kind = cfg.PrimaryKind
	}
	if kind == "" {
		kind = "lark"
	}
	key := kind
	if flags.instance != "" {
		if !config.ValidTaskloomInstance(flags.instance) {
			return errors.New("invalid --taskloom-instance name")
		}
		key += "-" + flags.instance
	}
	candidate, exists := cfg.Connection(key)
	if exists && candidate.DynamicTaskloom() {
		return errors.New("use --taskloom-bind to update this dynamic instance")
	}
	if exists && candidate.Kind != kind {
		return errors.New("platform connection name already in use")
	}
	if !exists {
		candidate = config.Platform{Kind: kind}
	}
	if flags.authPlugin != "" {
		candidate.AuthPlugin = flags.authPlugin
	}
	auth, err := assembly.Open[platform.Authenticator](ctx, candidate.LoginKind(), nil)
	if err != nil {
		return err
	}
	result, err := auth.Login(ctx, platform.LoginRequest{
		Out: out, ExistingID: flags.appID, NonInteractive: flags.nonInteract,
		ReadSecret: func() (string, error) { return readAppSecret(out, flags) },
		ReadCode: func() (string, error) {
			return promptSecretFrom(flags.input, out, "Enter the verification code shown on your phone: ")
		},
		Options: map[string]string{
			"tenantBrand": flags.tenantBrand, "noAddons": fmt.Sprint(flags.noAddons),
			"baseUrl": flags.taskloomURL, "owners": flags.taskloomOwns,
		},
		BeforeRemote: func() error {
			state.PendingPlatform = true
			state.PendingAppID = ""
			return setup.Save(rootEnv.paths, *state)
		},
	})
	if err != nil {
		return err
	}
	if flags.switchFrom != "" && candidate.References()["id"] == "" {
		return errors.New("no previous Taskloom account to switch from")
	}
	if previousRef := candidate.References()["id"]; previousRef != "" {
		previousID, err := credentials.NewResolver(store, os.LookupEnv).Resolve(ctx, previousRef)
		if err != nil {
			return fmt.Errorf("cannot verify existing platform identity; restore credential access or use a separate --home")
		}
		if kind == config.TaskloomKind {
			if err := confirmTaskloom(out, flags, previousID, candidate.Settings, result.Credentials["id"], result.Settings); err != nil {
				return err
			}
		} else if result.Credentials["id"] != previousID {
			return fmt.Errorf("login selected a different platform account; use a separate --home to preserve the current owner and sessions")
		}
	}
	if kind == config.TaskloomKind {
		flags.verifiedAgent = result.Credentials["id"]
		flags.verifiedTenant = result.Settings["tenant"]
		flags.expectedStarts = 1
		for _, other := range cfg.Platforms {
			base := other.Settings["baseUrl"]
			if other.DynamicTaskloom() && cfg.Taskloom != nil {
				base = cfg.Taskloom.BaseURL
			}
			if other.Kind != kind || other.ConnectionKey() == key || other.Settings["tenant"] != "" && other.Settings["tenant"] != flags.verifiedTenant || (!flags.restartTaskloom && base != result.Settings["baseUrl"]) {
				continue
			}
			id := other.Settings["subject"]
			if !other.DynamicTaskloom() {
				id, err = credentials.NewResolver(store, os.LookupEnv).Resolve(ctx, other.References()["id"])
			}
			if err != nil {
				return fmt.Errorf("cannot verify identity of %s", other.ConnectionKey())
			}
			if id != flags.verifiedAgent {
				continue
			}
			// Startup logs identify only tenant and Agent, so count all matching servers.
			flags.expectedStarts++
			if base == result.Settings["baseUrl"] {
				return fmt.Errorf("Taskloom account already configured as %s", other.ConnectionKey())
			}
		}
	}
	saved, err := platform.SaveLogin(ctx, store, cfg.InstallID, key, result)
	if err != nil {
		return err
	}
	candidate.Credentials = saved.References
	if kind == config.TaskloomKind {
		for _, key := range []string{"agentId", "policy"} {
			if v := candidate.Settings[key]; v != "" {
				saved.Settings[key] = v
			}
		}
	}
	candidate.Settings = saved.Settings
	if flags.instance != "" {
		candidate.Settings["instance"] = flags.instance
	}
	candidate.AppIDRef = ""
	candidate.AppSecretRef = ""
	candidate.AllowFrom = flags.allowFrom
	cfg.UpsertPlatform(candidate)
	state.PendingPlatform = false
	state.PendingAppID = ""
	if err := setup.Save(rootEnv.paths, *state); err != nil {
		return err
	}
	fmt.Fprintln(out, "Platform login saved and verified (configuration contains references only).")
	return nil
}

func displayOr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// readAppSecret obtains the app secret without ever accepting it from argv.
func readAppSecret(out io.Writer, flags *setupFlags) (string, error) {
	in := flags.input
	if in == nil {
		in = os.Stdin
	}
	prompt := "Paste the app secret (input hidden): "
	if flags.platformKind == config.TaskloomKind {
		prompt = "Paste the Taskloom Agent credential (input hidden): "
	}
	if flags.userMCP {
		prompt = "Paste the personal Taskloom credential (input hidden): "
	}
	if _, tty := terminalFD(in); flags.secretStdin || !tty {
		prompt = ""
	}
	return promptSecretFrom(in, out, prompt)
}

func terminalFD(port any) (int, bool) {
	f, ok := port.(interface{ Fd() uintptr })
	if !ok {
		return 0, false
	}
	fd := int(f.Fd())
	return fd, term.IsTerminal(fd)
}

// promptSecretFrom never reads beyond the requested line or redirects borrowed input.
func promptSecretFrom(in io.Reader, out io.Writer, prompt string) (string, error) {
	if in == nil {
		in = os.Stdin
	}
	if fd, tty := terminalFD(in); tty {
		fmt.Fprint(out, prompt)
		raw, err := term.ReadPassword(fd)
		fmt.Fprintln(out)
		if err != nil {
			return "", fmt.Errorf("read secret: %w", err)
		}
		return strings.TrimSpace(string(raw)), nil
	}
	var line strings.Builder
	var b [1]byte
	for {
		n, err := in.Read(b[:])
		if n > 0 {
			if b[0] == '\n' {
				return strings.TrimSpace(line.String()), nil
			}
			line.WriteByte(b[0])
		}
		if err != nil {
			if line.Len() > 0 && errors.Is(err, io.EOF) {
				return strings.TrimSpace(line.String()), nil
			}
			return "", fmt.Errorf("read secret from stdin: %w", err)
		}
	}
}
