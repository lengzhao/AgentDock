// Command agentdock runs AI agents as always-on assistants.
package main

import (
	"github.com/lengzhao/AgentDock/startup"
	"github.com/lengzhao/pluginkit/app"
)

func main() { app.Main(startup.Profile()) }
