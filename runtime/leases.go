package runtime

import (
	"context"
	"sync"

	"github.com/lengzhao/AgentDock/platform/taskloom"
	"github.com/lengzhao/agentkit"
	"github.com/lengzhao/pluginkit/build"
)

type binding struct {
	feed            *taskloom.DynamicFeed
	subject, tenant string
}

// Start exchanges and renewals only after a successful build. Run joins them on every exit.
type leaseRunner struct {
	agentkit.Runner
	account  *taskloom.Account
	bindings []binding
}

func (r *leaseRunner) Run(ctx context.Context, result *build.Result) error {
	child, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	for _, l := range r.bindings {
		wg.Go(func() { l.feed.Serve(child, r.account, l.subject, l.tenant) })
	}
	return r.Runner.Run(child, result)
}
