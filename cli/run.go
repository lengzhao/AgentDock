package cli

import (
	"errors"
	"fmt"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/runtime/application"
	"github.com/lengzhao/AgentDock/runtime/application/terminal"
	"github.com/lengzhao/pluginkit/app/configio"
	"github.com/lengzhao/pluginkit/app/launch"
	"github.com/spf13/cobra"
)

type runOptions struct {
	path   string
	source launch.Source
	graph  map[string]any
	kind   string
}

func newRunCmd() *cobra.Command { cmd, _ := newRunCmdWithSource(nil); return cmd }
func newRunCmdWithSource(source launch.Source) (*cobra.Command, *runOptions) {
	o := &runOptions{source: source}
	cmd := &cobra.Command{Use: "run", Short: "Run the bot in the foreground", Long: `Run the bot in the foreground.

This is the same process the background service runs; the only difference is who
supervises it. A single-instance lock prevents a foreground run and the service
from consuming the same installation at once.`, RunE: func(cmd *cobra.Command, args []string) error {
		return terminal.Command(terminal.Project(launch.RunMain(cmd.Context(), o.graph, "main", launch.Invocation{Args: args, In: cmd.InOrStdin(), Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()}), "main", o.kind))
	}}
	cmd.Flags().StringVar(&o.path, "app-config", "", "application main graph YAML path")
	return cmd, o
}

// resolve runs before presets or installation directories can be written.
func (o *runOptions) resolve(cmd *cobra.Command) error {
	o.graph = map[string]any{"main": map[string]any{"use": application.Kind}}
	if cmd.Flags().Changed("app-config") {
		if o.path == "" {
			return WithExitCode(2, errors.New("--app-config requires a non-empty path"))
		}
		if o.source == nil {
			return errors.New("application configuration source unavailable")
		}
		doc, err := o.source.Load(cmd.Context(), o.path)
		if err != nil {
			return err
		}
		o.graph, err = configio.Decode(doc)
		if err != nil {
			return err
		}
	}
	node, ok := o.graph["main"].(map[string]any)
	if !ok {
		return errors.New("application graph requires a main object")
	}
	kind, ok := node["use"].(string)
	if !ok || kind == "" {
		return errors.New("application main requires a non-empty use string")
	}
	o.kind = kind
	if kind != application.Kind {
		for _, name := range []string{"home", "credential-store", "verbose"} {
			if cmd.Flags().Changed(name) {
				return WithExitCode(2, fmt.Errorf("explicit --%s requires agentdock/app/main", name))
			}
		}
		return nil
	}
	cfg, ok := node["config"].(map[string]any)
	if raw := node["config"]; raw != nil && !ok {
		return errors.New("application main config must be an object")
	}
	if cfg == nil {
		cfg = map[string]any{}
		node["config"] = cfg
	}
	// JSON struct matching is case-insensitive; reject noncanonical or unknown
	// keys before writing installation metadata or merging explicit flags.
	for key := range cfg {
		switch key {
		case "home", "credentialStoreKind", "verbose":
		default:
			return fmt.Errorf("unsupported application main config field %q", key)
		}
	}
	for _, field := range []struct {
		flag, key string
		dest      *string
	}{{"home", "home", &rootEnv.homeOverride}, {"credential-store", "credentialStoreKind", &rootEnv.storeOverride}} {
		if raw, exists := cfg[field.key]; exists && !cmd.Flags().Changed(field.flag) {
			v, ok := raw.(string)
			if !ok {
				return fmt.Errorf("application main %s must be a string", field.key)
			}
			*field.dest = v
		}
	}
	if raw, exists := cfg["verbose"]; exists && !cmd.Flags().Changed("verbose") {
		v, ok := raw.(bool)
		if !ok {
			return errors.New("application main verbose must be a boolean")
		}
		rootEnv.verbose = v
	}
	return nil
}
func (o *runOptions) bindResolved() {
	if o.kind != application.Kind {
		return
	}
	cfg := o.graph["main"].(map[string]any)["config"].(map[string]any)
	cfg["home"] = rootEnv.home
	cfg["credentialStoreKind"] = rootEnv.storeOverride
	cfg["verbose"] = rootEnv.verbose
}

func platformNames(cfg config.Config) []string { return application.PlatformNames(cfg) }
