package ct

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
)

var handler = newLogHandler()
var logger = newLogger(&handler)

func usage() {
	logger.errorf("Usage: %v chaintest gen", os.Args[0])
	logger.errorf("Usage: %v chaintest run [-force-cache] [-json|-mihomo|-mihomo-complete] <config file>", os.Args[0])
}

type outfmt struct {
	json           bool
	mihomo         bool
	mihomoComplete bool
}

func (o *outfmt) flagCount() int8 {
	var n int8
	for _, set := range [...]bool{o.json, o.mihomo, o.mihomoComplete} {
		if set {
			n++
		}
	}
	return n
}

func Main(args []string) int {
	net.DefaultResolver.PreferGo = false
	net.DefaultResolver.Dial = nil

	type runParams struct {
		config     string
		forceCache bool
		out        outfmt
	}
	var params runParams

	if len(args) < 1 {
		usage()
		return 1
	}

	switch args[0] {
	case "gen":
		if config, err := yaml.Marshal(defaultConfig()); err != nil {
			logger.errorf("Failed to marshal config: %v", err)
			return 1
		} else {
			fmt.Print(string(config))
		}
		return 0
	case "run":
		fs := flag.NewFlagSet("chaintest run", flag.ContinueOnError)
		fs.BoolVar(&params.forceCache, "force-cache", false, "Use cache even if it's expired")
		fs.BoolVar(&params.out.json, "json", false, "Output json")
		fs.BoolVar(&params.out.mihomo, "mihomo", false, "Output mihomo config fragment")
		fs.BoolVar(&params.out.mihomoComplete, "mihomo-complete", false, "Output complete mihomo config")

		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		rest := fs.Args()
		if len(rest) != 1 || params.out.flagCount() > 1 {
			usage()
			return 1
		}
		params.config = rest[0]
	default:
		usage()
		return 1
	}

	logrus.SetLevel(logrus.ErrorLevel)
	logrus.SetFormatter(&handler)
	logrus.SetOutput(os.Stderr)

	if params.out.flagCount() > 0 {
		handler.logSuccessToStderr()
	}

	cfg := config{}

	if data, err := os.ReadFile(params.config); err != nil {
		logger.errorf("Failed to read config: %v", err)
		return 1
	} else {
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		decoder.KnownFields(true)
		if err = decoder.Decode(&cfg); err != nil {
			logger.errorf("Failed to parse config: %v", err)
			return 1
		}
	}

	if cfg, err := yaml.Marshal(cfg); err == nil {
		logger.debugf("Config:\n%v", strings.TrimSuffix(string(cfg), "\n"))
	}

	if len(cfg.Layers) == 0 {
		logger.errorf("No proxy layers configured")
		return 1
	}

	for li, l := range cfg.Layers {
		if len(l.Sources) == 0 {
			logger.errorf("No sources found for layer %v", li+1)
			return 1
		}
	}

	ctx := context.Background()

	logger.infof("Loading sources..")
	sources := newListFetcher(ctx, cfg, params.forceCache).fetchLists()
	if len(sources) == 0 {
		logger.errorf("No sources loaded")
		return 1
	}
	var all []node
	for _, ps := range sources {
		all = append(all, ps...)
	}
	logger.successf("Loaded %v sources (%v total, %v unique)", len(sources), len(all), len(uniq(all, func(n node) string { return n.hash })))

	layers := make([][]node, len(cfg.Layers))
	for li, l := range cfg.Layers {
		layer := &layers[li]
		for _, s := range l.Sources {
			if proxies, ok := sources[s.URL]; ok {
				*layer = append(*layer, proxies...)
			}
		}
		if len(*layer) == 0 {
			logger.errorf("No sources fetched for layer %v", li+1)
			return 1
		}
		*layer = uniq(*layer, func(p node) string { return p.hash })
		logger.successf("%v proxies on layer %v", len(*layer), li+1)
	}

	result := newChainTester(cfg, ctx, layers).test()
	if params.out.flagCount() > 0 {
		var out []byte
		var err error
		if params.out.json {
			out, err = jsonOutput(result)
		} else {
			out, err = mihomoOutput(&cfg, result, params.out.mihomoComplete)
		}
		if err != nil {
			logger.errorf("Failed to serialize output: %v", err)
			return 1
		}
		fmt.Println(strings.TrimSuffix(string(out), "\n"))
	}

	if len(last(result).proxyLines()) == 0 {
		return 2
	}
	return 0
}
