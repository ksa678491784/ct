package ct

import (
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func decodeConfig(t *testing.T, doc string) config {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(doc))
	dec.KnownFields(true)
	var cfg config
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	return cfg
}

const minimalValid = `
layers:
  - sources:
      - https://example.com/subs.txt
`

func TestConfigDefaults(t *testing.T) {
	cfg := decodeConfig(t, minimalValid)
	if cfg.Concurrency != 10 {
		t.Errorf("concurrency default = %d, want 10", cfg.Concurrency)
	}
	if cfg.FetchTimeout != 2000 {
		t.Errorf("fetch-timeout default = %d, want 2000", cfg.FetchTimeout)
	}
	if cfg.Cache.Ttl != 3600 {
		t.Errorf("cache ttl default = %d, want 3600", cfg.Cache.Ttl)
	}
	l := cfg.Layers[0]
	if l.Name != "Layer 1" {
		t.Errorf("layer name = %q, want %q", l.Name, "Layer 1")
	}
	if l.Count != 3 {
		t.Errorf("layer n default = %d, want 3", l.Count)
	}
	if l.Check.Timeout != 200 {
		t.Errorf("check timeout default = %d, want 200", l.Check.Timeout)
	}
	if l.Check.RegexTimeout != defaultRegexTimeoutMs {
		t.Errorf("regex-timeout default = %d, want %d", l.Check.RegexTimeout, defaultRegexTimeoutMs)
	}
	if l.Check.BodyLimit != defaultBodyLimit {
		t.Errorf("body-limit default = %d, want %d", l.Check.BodyLimit, defaultBodyLimit)
	}
}

func decodeErr(t *testing.T, doc string) error {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(doc))
	dec.KnownFields(true)
	var cfg config
	return dec.Decode(&cfg)
}

func TestConfigRejectsBadConcurrency(t *testing.T) {
	if err := decodeErr(t, "concurrency: -1\n"+minimalValid); err == nil {
		t.Fatal("negative concurrency accepted")
	}
}

func TestConfigRejectsHugeN(t *testing.T) {
	doc := `
layers:
  - n: 10001
    sources:
      - https://example.com/subs.txt
`
	if err := decodeErr(t, doc); err == nil {
		t.Fatal("n=10001 accepted")
	}
}

func TestConfigAcceptsBoundaryN(t *testing.T) {
	doc := `
layers:
  - n: 10000
    sources:
      - https://example.com/subs.txt
`
	decodeConfig(t, doc)
}

func TestCheckValidation(t *testing.T) {
	valid := check{URL: "http://x", ExpectedStatus: 204}
	nested := check{And: []check{valid}}

	cases := []struct {
		name    string
		check   check
		wantErr bool
	}{
		{"valid leaf", valid, false},
		{"valid nested", nested, false},
		{"empty", check{}, true},
		{"missing status", check{URL: "http://x"}, true},
		{"missing url", check{ExpectedStatus: 204}, true},
		{"and plus url", check{URL: "http://x", ExpectedStatus: 204, And: []check{valid}}, true},
		{"or plus url", check{URL: "http://x", ExpectedStatus: 204, Or: []check{valid}}, true},
	}
	for _, tc := range cases {
		err := tc.check.handleCheck(0, defaultRegexTimeout)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr = %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestCheckDepthLimit(t *testing.T) {
	leaf := check{URL: "http://x", ExpectedStatus: 204}
	wrap := func(n int) check {
		c := leaf
		for i := 0; i < n; i++ {
			c = check{And: []check{c}}
		}
		return c
	}
	c6, c7 := wrap(6), wrap(7)
	if err := c6.handleCheck(0, defaultRegexTimeout); err != nil {
		t.Errorf("6-deep nesting rejected: %v", err)
	}
	if err := c7.handleCheck(0, defaultRegexTimeout); err == nil {
		t.Error("7-deep nesting accepted, want depth error")
	}
}

func TestCheckLimitOverrides(t *testing.T) {
	doc := `
layers:
  - check:
      regex-timeout: 500
      body-limit: 2048
      url: https://example.com
      status: 200
      regex: foo
    sources:
      - https://example.com/subs.txt
`
	cfg := decodeConfig(t, doc)
	lc := cfg.Layers[0].Check
	if lc.RegexTimeout != 500 {
		t.Errorf("regex-timeout = %d, want 500", lc.RegexTimeout)
	}
	if lc.BodyLimit != 2048 {
		t.Errorf("body-limit = %d, want 2048", lc.BodyLimit)
	}
	if got := lc.Check.regex.MatchTimeout; got != 500*time.Millisecond {
		t.Errorf("compiled regex MatchTimeout = %v, want 500ms", got)
	}
}

func TestConfigRejectsOversizedCheckLimits(t *testing.T) {
	docs := []string{
		"layers:\n  - check:\n      regex-timeout: 10001\n      url: https://example.com\n      status: 200\n    sources:\n      - https://example.com/subs.txt\n",
		"layers:\n  - check:\n      body-limit: 1048577\n      url: https://example.com\n      status: 200\n    sources:\n      - https://example.com/subs.txt\n",
	}
	for _, doc := range docs {
		if err := decodeErr(t, doc); err == nil {
			t.Fatalf("oversized check limit accepted: %q", doc)
		}
	}
}

func TestConfigAcceptsBoundaryCheckLimits(t *testing.T) {
	doc := "layers:\n  - check:\n      regex-timeout: 10000\n      body-limit: 1048576\n      url: https://example.com\n      status: 200\n    sources:\n      - https://example.com/subs.txt\n"
	decodeConfig(t, doc)
}

func TestGenRoundTrip(t *testing.T) {
	out, err := yaml.Marshal(defaultConfig())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	dec := yaml.NewDecoder(strings.NewReader(string(out)))
	dec.KnownFields(true)
	var cfg config
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("round-trip decode failed: %v\n%s", err, out)
	}
	if len(cfg.Layers) != len(defaultConfig().Layers) {
		t.Fatalf("layers = %d, want %d", len(cfg.Layers), len(defaultConfig().Layers))
	}
	if cfg.Concurrency != defaultConfig().Concurrency {
		t.Errorf("concurrency = %d", cfg.Concurrency)
	}
}
