package ct

import (
	"encoding/hex"

	"github.com/davegardnerisme/deephash"
	"github.com/metacubex/mihomo/adapter"
	C "github.com/metacubex/mihomo/constant"
	T "github.com/metacubex/mihomo/tunnel"
)

type node struct {
	proxy   C.Proxy
	line    string
	mapping map[string]any
	hash    string
}

func hashMapping(mapping map[string]any) string {
	return hex.EncodeToString(deephash.Hash(mapping))
}

func newNode(mapping map[string]any, line string) (node, error) {
	proxy, err := adapter.ParseProxy(mapping, adapter.WithTunnelForAPI(T.Tunnel))
	if err != nil {
		return node{}, err
	}
	return node{
		proxy:   proxy,
		line:    line,
		mapping: mapping,
		hash:    hashMapping(mapping),
	}, nil
}
