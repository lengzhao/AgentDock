package application

import (
	"context"
	"errors"
	"github.com/lengzhao/AgentDock/credentials"
	"testing"
)

func TestCredentialAliasesPreserveNamespaceAndMemoryIsolation(t *testing.T) {
	for _, kind := range []string{"", "keyring", "agentdock/credentials-keyring"} {
		store, err := OpenStore(kind)
		if err != nil {
			t.Fatal(err)
		}
		keyring, ok := store.(*credentials.KeyringStore)
		if !ok || keyring.ServicePrefix != "io.agentdock" {
			t.Fatal("wrong credential namespace", kind)
		}
	}
	first, err := OpenStore("memory")
	if err != nil {
		t.Fatal(err)
	}
	second, err := OpenStore("agentdock/credentials-memory")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := first.Set(ctx, "fixture", "account", "value"); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Get(ctx, "fixture", "account"); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatal("memory stores shared state", err)
	}
}
