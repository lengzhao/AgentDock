package cli

import (
	"context"
	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/credentials"
	"github.com/lengzhao/AgentDock/ownerbinding"
	"io"
)

func autoBindApplicationOwner(ctx context.Context, out io.Writer, cfg config.Config, resolver *credentials.Resolver) error {
	return ownerbinding.Bind(ctx, out, cfg, resolver, rootEnv.paths, rootEnv.accessPlatform)
}
func tryAutoBindApplicationOwner(ctx context.Context, out io.Writer, cfg config.Config, resolver *credentials.Resolver) {
	ownerbinding.ReportUnavailable(out, autoBindApplicationOwner(ctx, out, cfg, resolver))
}
