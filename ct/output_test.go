package ct

import (
	"testing"

	"github.com/metacubex/mihomo/adapter"
	"gopkg.in/yaml.v3"
)

func fixtureNode(t *testing.T, name string) node {
	t.Helper()
	proxy, err := adapter.ParseProxy(map[string]any{"name": name, "type": "reject"})
	if err != nil {
		t.Fatalf("ParseProxy(%v): %v", name, err)
	}
	return node{
		proxy:   proxy,
		line:    "line-" + name,
		mapping: map[string]any{"name": name, "type": "reject"},
		hash:    "hash-" + name,
	}
}

func TestJsonOutputShape(t *testing.T) {
	result := []chains{
		{{proxies: []node{fixtureNode(t, "a"), fixtureNode(t, "b")}, delay: 5}},
	}
	out, err := jsonOutput(result)
	if err != nil {
		t.Fatalf("jsonOutput: %v", err)
	}
	s := string(out)
	want := `[[["line-a","line-b"]]]`
	if s != want {
		t.Fatalf("jsonOutput = %s, want %s", s, want)
	}
}

func testMihomoCfg() config {
	return config{
		Layers: []layerConfig{
			{
				Name: "Layer 1",
				Mihomo: mihomoLayerConfig{
					ProxyGroupsProps: map[string]any{
						"type": "url-test",
						"url":  "http://example.com/",
					},
				},
			},
		},
	}
}

func TestMihomoOutputFragment(t *testing.T) {
	cfg := testMihomoCfg()
	result := []chains{
		{
			{proxies: []node{fixtureNode(t, "a")}, delay: 1},
			{proxies: []node{fixtureNode(t, "b")}, delay: 2},
		},
	}
	out, err := mihomoOutput(&cfg, result, false)
	if err != nil {
		t.Fatalf("mihomoOutput: %v", err)
	}

	var m map[string]any
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, out)
	}

	proxies, ok := m["proxies"].([]any)
	if !ok || len(proxies) != 2 {
		t.Fatalf("proxies = %v", m["proxies"])
	}
	groups, ok := m["proxy-groups"].([]any)
	if !ok || len(groups) != 1 {
		t.Fatalf("proxy-groups = %v", m["proxy-groups"])
	}
	g := groups[0].(map[string]any)
	if g["name"] != "Layer 1" || g["type"] != "url-test" {
		t.Fatalf("group = %v", g)
	}
	gp, ok := g["proxies"].([]any)
	if !ok || len(gp) != 2 {
		t.Fatalf("group proxies = %v", g["proxies"])
	}
}

func TestMihomoOutputSkeletonMerge(t *testing.T) {
	cfg := testMihomoCfg()
	cfg.MihomoOutput = map[string]any{
		"mode":    "rule",
		"proxies": []any{"PRE-EXISTING"},
	}
	result := []chains{
		{{proxies: []node{fixtureNode(t, "a")}, delay: 1}},
	}
	out, err := mihomoOutput(&cfg, result, true)
	if err != nil {
		t.Fatalf("mihomoOutput: %v", err)
	}

	var m map[string]any
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, out)
	}

	if m["mode"] != "rule" {
		t.Fatalf("skeleton key dropped: %v", m)
	}
	proxies := m["proxies"].([]any)
	if len(proxies) != 2 {
		t.Fatalf("proxies = %v", proxies)
	}
	if proxies[0].(map[string]any)["name"] != "a" {
		t.Fatalf("generated proxy not first: %v", proxies[0])
	}
	if proxies[1] != "PRE-EXISTING" {
		t.Fatalf("skeleton proxy not preserved: %v", proxies[1])
	}
	if _, ok := m["proxy-groups"]; !ok {
		t.Fatal("proxy-groups missing from merged output")
	}
}

func TestMihomoOutputSkeletonNoOverlap(t *testing.T) {
	cfg := testMihomoCfg()
	cfg.MihomoOutput = map[string]any{"mode": "global"}
	result := []chains{
		{{proxies: []node{fixtureNode(t, "a")}, delay: 1}},
	}
	out, err := mihomoOutput(&cfg, result, true)
	if err != nil {
		t.Fatalf("mihomoOutput: %v", err)
	}

	var m map[string]any
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["mode"] != "global" {
		t.Fatalf("mode = %v", m["mode"])
	}
	if len(m["proxies"].([]any)) != 1 {
		t.Fatalf("proxies = %v", m["proxies"])
	}
}
