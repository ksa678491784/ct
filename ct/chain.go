package ct

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/metacubex/mihomo/adapter"
	C "github.com/metacubex/mihomo/constant"
	T "github.com/metacubex/mihomo/tunnel"
)

type chains []chain

func (c *chains) proxyLines() [][]string {
	proxyLines := [][]string{}
	for _, ps := range *c {
		lines := []string{}
		for _, p := range ps.proxies {
			lines = append(lines, p.line)
		}
		proxyLines = append(proxyLines, lines)
	}
	return proxyLines
}

func (c *chains) mihomoConfig(lc *layerConfig) ([]map[string]any, map[string]any) {
	outProxies := []map[string]any{}
	proxies := []string{}
	for _, ps := range *c {
		final := *last(ps.proxies)
		outProxies = append(outProxies, final.mapping)
		proxies = append(proxies, final.proxy.Name())
	}

	outGroup := map[string]any{"name": lc.Name}
	maps.Copy(outGroup, lc.Mihomo.ProxyGroupsProps)
	if skelProxies, exists := outGroup["proxies"].([]any); exists {
		outGroup["proxies"] = append(unpackArray(proxies), skelProxies...)
	} else {
		outGroup["proxies"] = proxies
	}
	return outProxies, outGroup
}

type chainTester struct {
	cfg    config
	ctx    context.Context
	layers [][]node
}

func newChainTester(cfg config, ctx context.Context, layers [][]node) chainTester {
	return chainTester{
		cfg:    cfg,
		ctx:    ctx,
		layers: layers,
	}
}

type chain struct {
	proxies []node
	delay   uint16
}

func (ct chainTester) test() []chains {
	working := make([]chains, len(ct.layers))
	registered := make(map[string]C.Proxy)
	namesByHash := make(map[string]string)
	for li := range ct.layers {
		cfgl := ct.cfg.Layers[li]
		logger.infof("=== Testing layer %v (n=%v, timeout=%vms) ===", li+1, cfgl.Count, cfgl.Check.Timeout)

		prevLayer := []chain(nil)
		if li != 0 {
			prevLayer = working[li-1]
		}

		workingLayer := &working[li]
		*workingLayer = ct.testLayer(li, prevLayer, namesByHash)
		slices.SortStableFunc(*workingLayer, func(a, b chain) int {
			return cmp.Compare(a.delay, b.delay)
		})
		if len(*workingLayer) == 0 {
			logger.errorf("No working proxies in layer %v", li+1)
			return working
		}

		logger.successf("Layer %v: %v working", li+1, len(*workingLayer))
		printChain(*workingLayer, namesByHash)

		next := maps.Clone(registered)
		for _, w := range *workingLayer {
			final := *last(w.proxies)
			next[final.proxy.Name()] = final.proxy
		}
		registered = next
		T.UpdateProxies(registered, nil)
	}
	return working
}

func printChain(chs []chain, namesByHash map[string]string) {
	for _, c := range chs {
		logger.successf("  - %v (%vms)", namesByHash[(*last(c.proxies)).hash], c.delay)
		for pi, p := range c.proxies {
			logger.successf("    %v: %v", pi+1, p.line)
		}
	}
}

func makeProxyChain(orig node, name string, dialer *string) (node, error) {
	m := make(map[string]any)
	maps.Copy(m, orig.mapping)
	if dialer != nil {
		m["dialer-proxy"] = *dialer
	}
	m["name"] = name
	proxy, err := adapter.ParseProxy(m, adapter.WithTunnelForAPI(T.Tunnel))
	if err != nil {
		return node{}, err
	}
	return node{
		proxy:   proxy,
		line:    orig.line,
		mapping: m,
		hash:    hashMapping(m),
	}, nil
}

func (ct chainTester) testLayer(layer int, prev []chain, namesByHash map[string]string) []chain {
	ctx, cancel := context.WithCancel(ct.ctx)
	defer cancel()

	lc := ct.cfg.Layers[layer]
	wg := sync.WaitGroup{}
	tester := singleProxyTester{
		check:      lc.Check.Check,
		ctx:        ctx,
		results:    make(chan singleProxyTesterResult, lc.Count),
		sem:        make(chan struct{}, ct.cfg.Concurrency),
		seenAddrs:  nil,
		seenAddrsM: sync.Mutex{},
		timeout:    time.Duration(lc.Check.Timeout) * time.Millisecond,
		bodyLimit:  int64(lc.Check.BodyLimit),
		wg:         &wg,
	}

	if lc.Check.SkipSameEndpoint {
		tester.seenAddrs = map[string]bool{}
	}

	proxies := ct.layers[layer]
	if prev == nil {
		total := len(proxies)
		for i, orig := range proxies {
			chained, err := makeProxyChain(orig, orig.hash, nil)
			if err != nil {
				logger.errorf("Failed to create proxy chain: %v", err)
				continue
			}
			namesByHash[chained.hash] = orig.proxy.Name()

			wg.Add(1)
			go tester.test([]node{}, chained, orig.proxy.Name(), i+1, total)
		}
	} else {
		total := len(proxies) * len(prev)
		i := 1
		for _, orig := range proxies {
			for _, prevChain := range prev {
				final := *last(prevChain.proxies)
				lastName := final.proxy.Name()

				chained, err := makeProxyChain(
					orig,
					fmt.Sprintf("%v->%v", lastName, orig.hash),
					&lastName,
				)
				if err != nil {
					logger.errorf("Failed to create proxy chain: %v", err)
					continue
				}
				name := fmt.Sprintf("%v -> %v", namesByHash[final.hash], orig.proxy.Name())
				namesByHash[chained.hash] = name

				wg.Add(1)
				go tester.test(prevChain.proxies, chained, name, i, total)
				i++
			}
		}
	}

	go func() {
		wg.Wait()
		close(tester.results)
	}()

	chain := []chain{}
	endpoints := map[string]struct{}{}
	for r := range tester.results {
		if r.skipped {
			continue
		}

		lastProxy := *last(r.chain.proxies)
		name := namesByHash[lastProxy.hash]
		addr := lastProxy.proxy.Addr()

		if r.err != nil {
			logger.errorf("Failed %v (%v): %v", addr, name, r.err)
			continue
		}
		if r.timeout {
			logger.errorf("Timed out %v (%v): %vms", addr, name, r.chain.delay)
			continue
		}

		if _, exists := endpoints[addr]; lc.Check.SkipSameEndpoint && exists {
			logger.warnf("Skipping %v (%v): already added", addr, name)
			continue
		}
		endpoints[addr] = struct{}{}

		logger.successf("Ok %v (%v): %dms", addr, name, r.chain.delay)

		chain = append(chain, r.chain)
		if len(chain) >= int(lc.Count) {
			logger.infof("Found %v working proxies, stopping", lc.Count)
			break
		}
	}
	return chain
}

type singleProxyTesterResult struct {
	chain   chain
	err     error
	skipped bool
	timeout bool
}

type singleProxyTester struct {
	check      check
	ctx        context.Context
	results    chan singleProxyTesterResult
	sem        chan struct{}
	seenAddrs  map[string]bool
	seenAddrsM sync.Mutex
	timeout    time.Duration
	bodyLimit  int64
	wg         *sync.WaitGroup
}

func extendChain(c []node, p node) []node {
	out := make([]node, 0, len(c)+1)
	out = append(out, c...)
	return append(out, p)
}

func (tp *singleProxyTester) test(c []node, p node, name string, cur int, total int) {
	defer tp.wg.Done()

	addr := p.proxy.Addr()
	if len(c) > 0 && (*last(c)).proxy.Addr() == addr {
		logger.warnf("[%v/%v] Skipping %v (%v): matches previous layer", cur, total, addr, name)
		tp.sendResult(singleProxyTesterResult{skipped: true})
		return
	}

	select {
	case tp.sem <- struct{}{}:
		defer func() { <-tp.sem }()
	case <-tp.ctx.Done():
		return
	}

	select {
	case <-tp.ctx.Done():
		return
	default:
	}

	if tp.seenAddrs != nil && tp.seenEndpoint(addr) {
		logger.warnf("[%v/%v] Skipping %v (%v): already added", cur, total, addr, name)
		tp.sendResult(singleProxyTesterResult{skipped: true})
		return
	}

	logger.infof("[%v/%v] Testing %v (%v)", cur, total, addr, name)
	delay, err := tp.checkProxy(&p, tp.check)
	timedOut := delay >= uint16(tp.timeout.Milliseconds())
	if err == nil && !timedOut && tp.seenAddrs != nil {
		tp.markEndpointSuccess(addr)
	}
	tp.sendResult(singleProxyTesterResult{
		chain:   chain{extendChain(c, p), delay},
		err:     err,
		timeout: timedOut,
	})
}

func (tp *singleProxyTester) sendResult(res singleProxyTesterResult) {
	select {
	case tp.results <- res:
	case <-tp.ctx.Done():
	}
}

func (tp *singleProxyTester) seenEndpoint(addr string) bool {
	tp.seenAddrsM.Lock()
	defer tp.seenAddrsM.Unlock()
	val, exists := tp.seenAddrs[addr]
	if !exists {
		tp.seenAddrs[addr] = false
		return false
	}
	return val
}

func (tp *singleProxyTester) markEndpointSuccess(addr string) {
	tp.seenAddrsM.Lock()
	defer tp.seenAddrsM.Unlock()
	tp.seenAddrs[addr] = true
}

func (tp *singleProxyTester) checkProxy(p *node, c check) (uint16, error) {
	if c.URL != "" {
		return tp.checkLeaf(p, c)
	}

	if len(c.And) > 0 {
		return tp.checkAnd(p, c.And)
	}

	if len(c.Or) > 0 {
		return tp.checkOr(p, c.Or)
	}

	return 0, fmt.Errorf("empty check node")
}

func (tp *singleProxyTester) checkLeaf(p *node, c check) (uint16, error) {
	ctx, cancel := context.WithTimeout(tp.ctx, tp.timeout)
	defer cancel()

	body, delay, err := fetchBody(ctx, p.proxy, c.URL, c.ExpectedStatus, tp.timeout, tp.bodyLimit)
	if err != nil {
		return 0, err
	}

	if c.Regex == "" {
		return delay, nil
	}
	if m, err := c.regex.FindStringMatch(string(body)); err != nil {
		return 0, fmt.Errorf("regex mismatch: %v", err)
	} else if m == nil {
		return 0, fmt.Errorf("regex mismatch")
	}
	return delay, nil
}

func (tp *singleProxyTester) checkAnd(p *node, checks []check) (uint16, error) {
	maxDelay := uint16(0)
	for _, sub := range checks {
		if delay, err := tp.checkProxy(p, sub); err != nil {
			return 0, err
		} else {
			maxDelay = max(delay, maxDelay)
		}
	}
	return maxDelay, nil
}

func (tp *singleProxyTester) checkOr(p *node, checks []check) (uint16, error) {
	for _, sub := range checks {
		if delay, err := tp.checkProxy(p, sub); err == nil {
			return delay, nil
		}
	}
	return 0, fmt.Errorf("all sub-checks failed")
}

func fetchBody(
	ctx context.Context,
	p C.Proxy,
	targetURL string,
	expectedStatus int,
	timeout time.Duration,
	bodyLimit int64,
) ([]byte, uint16, error) {
	metadata := C.Metadata{}
	if parsedURL, err := url.Parse(targetURL); err != nil {
		return nil, 0, err
	} else {
		port := parsedURL.Port()
		if port == "" {
			switch parsedURL.Scheme {
			case "https":
				port = "443"
			case "http":
				port = "80"
			default:
				return nil, 0, fmt.Errorf("%v scheme not supported", targetURL)
			}
		}

		if err := metadata.SetRemoteAddress(net.JoinHostPort(parsedURL.Hostname(), port)); err != nil {
			return nil, 0, err
		}
	}

	start := time.Now()
	conn, err := p.DialContext(ctx, &metadata)
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()

	resp, err := fetchClient{
		ctx:      ctx,
		skipCert: true,
		timeout:  timeout,
		url:      targetURL,
	}.do(func(c *http.Client, t *http.Transport) {
		t.DialContext = func(ctx context.Context, network string, addr string) (net.Conn, error) {
			return conn, nil
		}
		c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	})

	if err != nil {
		return nil, 0, err
	} else {
		defer resp.Body.Close()
		if resp.StatusCode != expectedStatus {
			return nil, 0, fmt.Errorf("unexpected status %v", resp.StatusCode)
		}
		body, err := readCapped(resp.Body, bodyLimit)
		if err != nil {
			return nil, 0, err
		} else {
			delay := time.Since(start).Milliseconds()
			if delay < 1 {
				delay = 1
			} else if delay > 65535 {
				delay = 65535
			}
			return body, uint16(delay), nil
		}
	}
}
