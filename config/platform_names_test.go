package config

import (
	"reflect"
	"testing"
)

func TestPlatformNamesKeepsPrimaryFirstOrder(t *testing.T) {
	cfg := Config{PrimaryKind: "lark", Platforms: []Platform{{Kind: "weixin"}, {Kind: "lark"}, {Kind: "feishu"}}}
	names := cfg.PlatformNames()
	if !reflect.DeepEqual(names, []string{"lark", "weixin", "feishu"}) {
		t.Fatal("connection ordering changed", names)
	}
	names[0] = "changed"
	if cfg.Platforms[1].Kind != "lark" {
		t.Fatal("returned names changed configuration")
	}
}

var platformNamesResult []string

func BenchmarkPlatformNames(b *testing.B) {
	cfg := Config{PrimaryKind: "lark", Platforms: []Platform{{Kind: "weixin"}, {Kind: "lark"}, {Kind: "feishu"}}}
	b.ReportAllocs()
	for b.Loop() {
		platformNamesResult = cfg.PlatformNames()
	}
}
