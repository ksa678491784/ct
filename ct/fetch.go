package ct

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/metacubex/mihomo/common/convert"
)

const maxSubscriptionSize = 64 << 20 // 64 MiB

func readCapped(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("body exceeds %v limit", limit)
	}
	return b, nil
}

type listFetcher struct {
	cache listFetcherCache
	cfg   config
	ctx   context.Context
}

type listFetcherCache struct {
	dir        string
	forceCache bool
	ttl        time.Duration
}

func newListFetcher(ctx context.Context, cfg config, forceCache bool) listFetcher {
	return listFetcher{
		listFetcherCache{
			cfg.Cache.Dir,
			forceCache,
			time.Duration(cfg.Cache.Ttl) * time.Second,
		},
		cfg,
		ctx,
	}
}

func (lf listFetcher) fetchLists() map[string][]node {
	type result struct {
		url     string
		proxies []node
		err     error
	}
	results := make(chan result)
	wg := sync.WaitGroup{}

	timeout := time.Duration(lf.cfg.FetchTimeout) * time.Millisecond
	sources := make(map[string][]node)

	for _, l := range lf.cfg.Layers {
		for _, s := range l.Sources {
			if _, ok := sources[s.URL]; ok {
				continue
			}
			sources[s.URL] = nil

			wg.Add(1)
			go func(src sourceConfig) {
				defer wg.Done()
				proxies, err := lf.fetchURL(src.URL, timeout, src.TlsSkip)
				results <- result{url: src.URL, proxies: proxies, err: err}
			}(s)
		}
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	for r := range results {
		if r.err != nil {
			delete(sources, r.url)
			logger.errorf("%v: %v", r.url, r.err)
			continue
		}
		sources[r.url] = r.proxies
	}
	return sources
}

func (lf *listFetcher) fetchURL(
	url string,
	timeout time.Duration,
	tlsSkip bool,
) ([]node, error) {
	localFile, isLocalFile := strings.CutPrefix(url, "file://")

	if !isLocalFile {
		if proxies := lf.cache.load(url); proxies != nil {
			return proxies, nil
		}
	}

	var buf []byte
	var err error

	logger.debugf("Loading %v..", url)
	if isLocalFile {
		f, openErr := os.Open(localFile)
		if openErr != nil {
			err = openErr
		} else {
			defer f.Close()
			buf, err = readCapped(f, maxSubscriptionSize)
		}
	} else {
		var resp *http.Response
		if resp, err = (fetchClient{
			ctx:      lf.ctx,
			skipCert: tlsSkip,
			timeout:  timeout,
			url:      url,
		}).do(nil); err != nil {
			return nil, fmt.Errorf("HTTP error: %w", err)
		} else {
			defer resp.Body.Close()
			buf, err = readCapped(resp.Body, maxSubscriptionSize)
		}
	}

	if err != nil {
		return nil, fmt.Errorf("read error: %w", err)
	}

	nodes := parseSubscription(buf, url)
	if len(nodes) == 0 {
		return nil, fmt.Errorf("source produced 0 proxies (empty or unrecognized content)")
	}

	if !isLocalFile {
		if err := lf.cache.save(url, buf); err != nil {
			logger.errorf("Failed to save cache for %v: %v", url, err)
		}
	}
	return nodes, nil
}

func parseSubscription(buf []byte, source string) []node {
	data := convert.DecodeBase64(buf)
	lines := bytes.Split(data, []byte("\n"))

	nodes := make([]node, 0, len(lines))
	names := make(map[string]struct{}, len(lines))

	for _, raw := range lines {
		line := strings.TrimRight(string(raw), " \r")
		if line == "" {
			continue
		}

		mappings, err := convert.ConvertsV2Ray([]byte(line))
		if err != nil {
			logger.warnf("Skipping line (%v): %v", source, err)
			continue
		}
		if len(mappings) == 0 {
			logger.warnf("Skipping unparseable line (%v): %v", source, truncate(line))
			continue
		}

		for _, mapping := range mappings {
			uniqueName(mapping, names)
			n, err := newNode(mapping, line)
			if err != nil {
				logger.warnf("Skipping proxy (%v): %v", source, err)
				continue
			}
			nodes = append(nodes, n)
		}
	}
	return nodes
}

func uniqueName(mapping map[string]any, used map[string]struct{}) {
	name, ok := mapping["name"].(string)
	if !ok || name == "" {
		name = "proxy"
	}
	candidate := name
	for i := 1; ; i++ {
		if _, taken := used[candidate]; !taken {
			break
		}
		candidate = fmt.Sprintf("%v-%v", name, i)
	}
	used[candidate] = struct{}{}
	mapping["name"] = candidate
}

type cachedProxies struct {
	Timestamp time.Time `json:"timestamp"`
	Data      []byte    `json:"data"`
}

func (lfc *listFetcherCache) filePath(url string) string {
	sum := sha256.Sum256([]byte(url))
	return filepath.Join(lfc.dir, hex.EncodeToString(sum[:])+".json")
}

func (lfc *listFetcherCache) load(url string) []node {
	if lfc.dir == "" {
		return nil
	}

	cached := cachedProxies{}

	if data, err := os.ReadFile(lfc.filePath(url)); err != nil {
		return nil
	} else if err := json.Unmarshal(data, &cached); err != nil {
		return nil
	}

	if !lfc.forceCache && time.Since(cached.Timestamp) > lfc.ttl {
		return nil
	}

	nodes := parseSubscription(cached.Data, url)
	if len(nodes) == 0 {
		return nil
	}
	logger.debugf("Cache hit for %v", url)
	return nodes
}

func (lfc *listFetcherCache) save(url string, data []byte) error {
	if lfc.dir == "" {
		return nil
	}

	if err := os.MkdirAll(lfc.dir, 0755); err != nil {
		return fmt.Errorf("create cache dir: %w", err)
	}

	cached := cachedProxies{
		Timestamp: time.Now(),
		Data:      data,
	}
	if jsonData, err := json.Marshal(cached); err == nil {
		return os.WriteFile(lfc.filePath(url), jsonData, 0644)
	} else {
		return err
	}
}
