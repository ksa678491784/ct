package ct

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	trojanLine = "trojan://pw123@127.0.0.1:443?sni=t.example#trojan-one"
	hy2Line    = "hysteria2://auth123@127.0.0.1:443?sni=h.example&insecure=1#hy2-one"
)

func vmessLine(t *testing.T) string {
	t.Helper()
	cfg := map[string]any{
		"v": "2", "ps": "vmess-one", "add": "127.0.0.1", "port": "443",
		"id": "b831381d-6323-4f93-8937-48af4a8a4a8a", "aid": "0",
		"net": "ws", "host": "s.example", "path": "/p", "tls": "tls",
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(raw)
}

func nodeLines(nodes []node) []string {
	out := []string{}
	for _, n := range nodes {
		out = append(out, n.line)
	}
	return out
}

func TestParseSubscriptionPlain(t *testing.T) {
	body := strings.Join([]string{
		trojanLine,
		"",
		"this is garbage",
		"://missing-scheme",
		vmessLine(t),
		hy2Line + "\r",
	}, "\n")

	nodes := parseSubscription([]byte(body), "test")
	if len(nodes) != 3 {
		t.Fatalf("got %d nodes, want 3: %v", len(nodes), nodeLines(nodes))
	}
	if nodes[0].line != trojanLine {
		t.Errorf("line not preserved: %q", nodes[0].line)
	}
	for _, n := range nodes {
		if n.proxy == nil || n.hash == "" || n.mapping["name"] == nil {
			t.Errorf("incomplete node: %+v", n)
		}
	}
}

func TestParseSubscriptionBase64(t *testing.T) {
	body := base64.StdEncoding.EncodeToString([]byte(trojanLine + "\n" + hy2Line))
	nodes := parseSubscription([]byte(body), "test")
	if len(nodes) != 2 {
		t.Fatalf("got %d nodes, want 2: %v", len(nodes), nodeLines(nodes))
	}
}

func TestParseSubscriptionNameCollisions(t *testing.T) {
	body := strings.Join([]string{
		"trojan://pw@127.0.0.1:443#dup",
		"trojan://pw@127.0.0.2:443#dup",
		"trojan://pw@127.0.0.3:443#dup-1",
	}, "\n")

	nodes := parseSubscription([]byte(body), "test")
	if len(nodes) != 3 {
		t.Fatalf("got %d nodes, want 3", len(nodes))
	}
	seen := map[string]bool{}
	for _, n := range nodes {
		name := n.mapping["name"].(string)
		if seen[name] {
			t.Fatalf("duplicate name %q (L1 regression)", name)
		}
		seen[name] = true
	}
}

func TestReadCappedRejectsOversized(t *testing.T) {
	_, err := readCapped(infiniteReader{}, 1024)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("readCapped err = %v, want exceeds-limit error", err)
	}
}

func TestReadCappedBoundary(t *testing.T) {
	const limit = 8
	if _, err := readCapped(strings.NewReader("12345678"), limit); err != nil {
		t.Fatalf("exact-limit body rejected: %v", err)
	}
	if _, err := readCapped(strings.NewReader("123456789"), limit); err == nil {
		t.Fatal("limit+1 body accepted")
	}
}

type infiniteReader struct{}

func (infiniteReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func TestFetchURLCacheBehavior(t *testing.T) {
	dir := t.TempDir()
	var hits atomic.Int32
	var serveGarbage atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if serveGarbage.Load() {
			io.WriteString(w, "portal html garbage\nnot a proxy\n")
			return
		}
		io.WriteString(w, trojanLine+"\n")
	}))
	defer srv.Close()
	serveGarbage.Store(true)

	mkFetcher := func() *listFetcher {
		return &listFetcher{
			cache: listFetcherCache{dir: dir, forceCache: false, ttl: time.Hour},
			cfg:   config{Cache: cacheConfig{Dir: dir, Ttl: 3600}},
			ctx:   context.Background(),
		}
	}

	url := srv.URL + "/subs.txt"

	if _, err := mkFetcher().fetchURL(url, 2*time.Second, false); err == nil {
		t.Fatal("garbage source unexpectedly succeeded")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("garbage was cached: %v", entries)
	}

	serveGarbage.Store(false)
	nodes, err := mkFetcher().fetchURL(url, 2*time.Second, false)
	if err != nil {
		t.Fatalf("valid fetch failed: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("got %d nodes, want 1", len(nodes))
	}
	entries, _ = os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("valid body not cached: %v", entries)
	}

	before := hits.Load()
	cached, err := mkFetcher().fetchURL(url, 2*time.Second, false)
	if err != nil || len(cached) != 1 {
		t.Fatalf("cache hit failed: err=%v nodes=%d", err, len(cached))
	}
	if hits.Load() != before {
		t.Fatal("cache miss on second fetch")
	}
}

func TestFetchURLLocalFile(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("subs.txt", []byte(trojanLine+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(dir, "subs.txt")

	lf := &listFetcher{
		cache: listFetcherCache{dir: t.TempDir()},
		cfg:   config{},
		ctx:   context.Background(),
	}

	if _, err := lf.fetchURL("file://"+abs, 2*time.Second, false); err != nil {
		t.Fatalf("absolute file URL failed: %v", err)
	}
	if _, err := lf.fetchURL("file://subs.txt", 2*time.Second, false); err != nil {
		t.Fatalf("relative file URL failed: %v", err)
	}
}

func TestFetchURLEmptyParseIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "\n\n")
	}))
	defer srv.Close()

	lf := &listFetcher{
		cache: listFetcherCache{dir: t.TempDir()},
		cfg:   config{},
		ctx:   context.Background(),
	}
	if _, err := lf.fetchURL(srv.URL+"/x", 2*time.Second, false); err == nil {
		t.Fatal("empty source unexpectedly succeeded")
	} else if !strings.Contains(err.Error(), "0 proxies") {
		t.Fatalf("unexpected error: %v", err)
	}
}
