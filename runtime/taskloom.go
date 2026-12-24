package runtime

import (
	"errors"

	"github.com/lengzhao/AgentDock/config"
	"github.com/lengzhao/AgentDock/platform/taskloom"
)

// taskloomAuthorizationEnv is set only while the runner graph is built.
const taskloomAuthorizationEnv = "AGENTDOCK_TASKLOOM_AUTHORIZATION"

func authorizationEnv(p config.Platform) string {
	if name := p.Settings["instance"]; name != "" {
		return taskloomAuthorizationEnv + "_" + name
	}
	return taskloomAuthorizationEnv
}

// attachTaskloom adds the Taskloom connection: AgentKit's platform/taskloom
// behind AgentDock's intake policy. It has no chat commands, env slash or
// inbound policy: wakes come from Taskloom's authorized change feed, not from
// people. It returns the node ID to multiplex.
func attachTaskloom(graph map[string]any, connection config.Platform, secrets Secrets) string {
	base := connection.Settings["baseUrl"]
	id := "platform." + connection.ConnectionKey()
	graph[id+".feed"] = Node{
		"use":    "platform/taskloom",
		"config": Node{"acpInitialization": true, "baseUrl": base, "authorizationEnv": authorizationEnv(connection), "agentId": connection.Settings["agentId"]},
	}
	if connection.DynamicTaskloom() {
		graph[id+".feed"].(Node)["use"] = taskloom.DynamicKind
	}
	if connection.TaskloomPolicy() == "server" {
		graph[id] = Node{"use": taskloom.RouteKind, "deps": Node{"inner": id + ".feed"}}
		return id
	}
	owners := make([]any, 0)
	for _, o := range connection.TaskloomOwners() {
		owners = append(owners, o)
	}
	graph[id] = Node{
		"use":    taskloom.OwnersKind,
		"config": Node{"instance": connection.Settings["instance"], "baseUrl": base, "secret": secrets.AppSecret, "owners": owners, "policy": connection.TaskloomPolicy(), "account": secrets.AppID, "tenant": connection.Settings["tenant"]},
		"deps":   Node{"inner": id + ".feed"},
	}
	if connection.DynamicTaskloom() {
		graph[id].(Node)["deps"].(Node)["authorization"] = id + ".feed"
	}
	return id
}

// Personal defaults never replace a task feed. The unnamed Agent remains
// the chat fallback only in installations without explicit MCP defaults.
func attachTaskloomMCP(cfg config.Config, secrets Secrets, graph map[string]any) error {
	defaults := Node{}
	for name, srv := range cfg.MCP {
		secret := secrets.MCP[name]
		if secret == "" {
			return errors.New("missing MCP credential")
		}
		defaults[name] = Node{"url": srv.URL, "secret": secret}
	}
	settings := Node{"defaults": defaults}
	if p, ok := cfg.Connection(config.TaskloomKind); ok && len(defaults) == 0 {
		settings["url"] = p.Settings["baseUrl"] + "/mcp"
		settings["secret"] = secrets.Platforms[config.TaskloomKind].AppSecret
	}
	seen := map[string]bool{}
	var owners []any
	for i, p := range cfg.Connections() {
		if p.Kind != config.TaskloomKind {
			id := "env.default"
			if i != 0 {
				id = "env." + p.Kind
			}
			owners = append(owners, id)
			continue
		}

		key := taskloom.SessionPrefix(p.Settings["baseUrl"], p.Settings["tenant"], secrets.Platforms[p.ConnectionKey()].AppID)
		if seen[key] {
			return errors.New("duplicate Taskloom account")
		}
		seen[key] = true
	}
	if len(seen) == 0 && len(defaults) == 0 {
		return nil
	}
	deps := Node{}
	if len(seen) > 0 {
		deps["workspace"] = "workspace.default"
	}
	if len(defaults) > 0 {
		deps["owners"] = owners
	}
	if graph["platform.multiplex"] != nil {
		deps["platform"] = "platform.multiplex"
	}
	node := Node{"use": taskloom.SessionMCPKind, "config": settings, "deps": deps}
	var inner any
	for _, entry := range graph["loop.default"].(Node)["deps"].(Node)["agents"].([]any) {
		deps := entry.(Node)["deps"].(Node)
		if inner == nil {
			inner = deps["sessionMcp"]
		}
		deps["sessionMcp"] = "session.taskloom-mcp"
	}
	if inner != nil {
		deps["inner"] = inner
	}
	graph["session.taskloom-mcp"] = node
	return nil
}

func attachTaskloomProfile(graph map[string]any, cfg config.Config, c config.Platform, secret Secrets, id string) Node {
	account := Node{"key": c.ConnectionKey(), "base": c.Settings["baseUrl"], "tenant": c.Settings["tenant"], "subject": secret.AppID}
	graph[id].(Node)["deps"].(Node)["workspace"] = "workspace.default"
	graph[id+".feed"].(Node)["config"].(Node)["profileMetadataKey"] = taskloom.ProfileMetadataKey
	// Only a strict, pinned executor can opt out of inline initialization.
	if a, ok := cfg.Agent(c.Settings["agentId"]); ok && nativeRoleFiles(a.Command) {
		account["nativeAgent"] = a.ID
	}
	return account
}
func nativeRoleFiles(argv []string) bool {
	if len(argv) != 3 || argv[0] != "npx" || argv[1] != "-y" {
		return false
	}
	switch argv[2] {
	case "@agentclientprotocol/claude-agent-acp@0.101.0", "@agentclientprotocol/claude-agent-acp@0.91.0", "@agentclientprotocol/codex-acp@2.18.0":
		return true
	}
	return false
}
