package ct

import (
	"fmt"
	"time"

	"github.com/dlclark/regexp2"
)

const (
	maxCheckDepth = 7
	maxLayerCount = 10000

	defaultRegexTimeoutMs = 1000
	maxRegexTimeoutMs     = 10000

	defaultBodyLimit = 64 << 10 // 64 KiB
	maxBodyLimit     = 1 << 20  // 1 MiB

	defaultRegexTimeout = time.Duration(defaultRegexTimeoutMs) * time.Millisecond
)

type config struct {
	Cache        cacheConfig    `yaml:"cache"`
	Concurrency  int            `yaml:"concurrency"`
	FetchTimeout uint16         `yaml:"fetch-timeout"`
	Layers       []layerConfig  `yaml:"layers"`
	MihomoOutput map[string]any `yaml:"mihomo-output"`
}

type cacheConfig struct {
	Dir string `yaml:"dir"`
	Ttl uint32 `yaml:"ttl-sec"`
}

type layerConfig struct {
	Check   checkConfig       `yaml:"check"`
	Mihomo  mihomoLayerConfig `yaml:"mihomo-output"`
	Count   uint32            `yaml:"n"`
	Name    string            `yaml:"name"`
	Sources []sourceConfig    `yaml:"sources"`
}

type check struct {
	And            []check `yaml:"and,omitempty"`
	Or             []check `yaml:"or,omitempty"`
	Regex          string  `yaml:"regex,omitempty"`
	ExpectedStatus int     `yaml:"status"`
	URL            string  `yaml:"url"`
	regex          *regexp2.Regexp
}

type checkConfig struct {
	Check            check  `yaml:"check,inline"`
	SkipSameEndpoint bool   `yaml:"skip-same-endpoint"`
	Timeout          uint16 `yaml:"timeout"`
	RegexTimeout     uint16 `yaml:"regex-timeout"`
	BodyLimit        uint32 `yaml:"body-limit"`
}

type userCheckConfig struct {
	And              []check `yaml:"and"`
	Or               []check `yaml:"or"`
	Regex            string  `yaml:"regex"`
	SkipSameEndpoint bool    `yaml:"skip-same-endpoint"`
	ExpectedStatus   int     `yaml:"status"`
	Timeout          uint16  `yaml:"timeout"`
	RegexTimeout     uint16  `yaml:"regex-timeout"`
	BodyLimit        uint32  `yaml:"body-limit"`
	URL              string  `yaml:"url"`
}

func (c *check) handleCheck(depth int, regexTimeout time.Duration) error {
	if depth == maxCheckDepth {
		return fmt.Errorf("max depth reached")
	}

	kinds := 0
	if len(c.And) > 0 {
		kinds++
	}
	if len(c.Or) > 0 {
		kinds++
	}
	if c.Regex != "" || c.URL != "" || c.ExpectedStatus != 0 {
		kinds++
	}
	if kinds != 1 {
		return fmt.Errorf("must contain either 'and', 'or', or a single check with 'url' and 'status' (optional 'regex')")
	}

	if len(c.And) == 0 && len(c.Or) == 0 {
		if c.ExpectedStatus == 0 {
			return fmt.Errorf("'status' must be filled")
		}
		if c.URL == "" {
			return fmt.Errorf("'url' must be filled")
		}
	}

	if c.Regex != "" {
		if compiled, err := regexp2.Compile(c.Regex, regexp2.None); err != nil {
			return fmt.Errorf("invalid regex %v: %v", c.Regex, err)
		} else {
			compiled.MatchTimeout = regexTimeout
			c.regex = compiled
		}
	}

	for _, l := range [][]check{c.And, c.Or} {
		for i := range l {
			if err := l[i].handleCheck(depth+1, regexTimeout); err != nil {
				return err
			}
		}
	}

	return nil
}

func (out *checkConfig) UnmarshalYAML(fn func(any) error) error {
	u := userCheckConfig{}
	if err := fn(&u); err != nil {
		return err
	}

	out.Check = check{
		And:            u.And,
		Or:             u.Or,
		Regex:          u.Regex,
		ExpectedStatus: u.ExpectedStatus,
		URL:            u.URL,
	}
	out.SkipSameEndpoint = u.SkipSameEndpoint
	out.Timeout = u.Timeout
	out.RegexTimeout = u.RegexTimeout
	out.BodyLimit = u.BodyLimit

	if out.RegexTimeout == 0 {
		out.RegexTimeout = defaultRegexTimeoutMs
	}
	if out.RegexTimeout > maxRegexTimeoutMs {
		return fmt.Errorf("regex-timeout must not exceed %v", maxRegexTimeoutMs)
	}
	if out.BodyLimit == 0 {
		out.BodyLimit = defaultBodyLimit
	}
	if out.BodyLimit > maxBodyLimit {
		return fmt.Errorf("body-limit must not exceed %v", maxBodyLimit)
	}

	if err := out.Check.handleCheck(0, time.Duration(out.RegexTimeout)*time.Millisecond); err != nil {
		return err
	}
	return nil
}

type mihomoLayerConfig struct {
	ProxyGroupsProps map[string]any `yaml:"proxy-group-props"`
}

type sourceConfig struct {
	TlsSkip bool   `yaml:"tls-skip"`
	URL     string `yaml:"url"`
}

func (out *sourceConfig) UnmarshalYAML(fn func(any) error) error {
	str := ""
	if err := fn(&str); err == nil {
		out.TlsSkip = false
		out.URL = str
		return nil
	}

	type S sourceConfig
	s := S{}
	if err := fn(&s); err != nil {
		return err
	}
	*out = sourceConfig(s)
	return nil
}

func (out *config) UnmarshalYAML(fn func(any) error) error {
	type C config
	c := C{}
	if err := fn(&c); err != nil {
		return err
	}

	*out = config(c)
	def := defaultConfig()

	if out.Concurrency == 0 {
		out.Concurrency = def.Concurrency
	}
	if out.Concurrency < 0 {
		return fmt.Errorf("concurrency must not be negative")
	}
	if out.FetchTimeout == 0 {
		out.FetchTimeout = def.FetchTimeout
	}
	if out.Cache.Ttl == 0 {
		out.Cache.Ttl = def.Cache.Ttl
	}

	defLayer := def.Layers[0]
	for li := range out.Layers {
		layer := &out.Layers[li]
		if layer.Check.Timeout == 0 {
			layer.Check.Timeout = defLayer.Check.Timeout
		}
		if layer.Check.RegexTimeout == 0 {
			layer.Check.RegexTimeout = defLayer.Check.RegexTimeout
		}
		if layer.Check.BodyLimit == 0 {
			layer.Check.BodyLimit = defLayer.Check.BodyLimit
		}
		if layer.Mihomo.ProxyGroupsProps == nil {
			layer.Mihomo.ProxyGroupsProps = defLayer.Mihomo.ProxyGroupsProps
		}
		if layer.Count == 0 {
			layer.Count = defLayer.Count
		}
		if layer.Count > maxLayerCount {
			return fmt.Errorf("layer %v: n must not exceed %v", li+1, maxLayerCount)
		}
		if layer.Name == "" {
			layer.Name = fmt.Sprintf("Layer %v", li+1)
		}
	}
	return nil
}

func defaultConfig() config {
	return config{
		Cache: cacheConfig{
			Dir: ".ct-cache",
			Ttl: 3600,
		},
		Concurrency:  10,
		FetchTimeout: 2000,
		Layers: []layerConfig{
			{
				Check: checkConfig{
					Check: check{
						ExpectedStatus: 204,
						URL:            "https://www.gstatic.com/generate_204",
					},
					SkipSameEndpoint: true,
					Timeout:          200,
					RegexTimeout:     defaultRegexTimeoutMs,
					BodyLimit:        defaultBodyLimit,
				},
				Mihomo: mihomoLayerConfig{
					map[string]any{
						"type": "url-test",
					},
				},
				Count: 3,
				Name:  "Layer 1",
				Sources: []sourceConfig{
					{
						TlsSkip: false,
						URL:     "https://example.com/subscription.txt",
					},
				},
			},
			{
				Check: checkConfig{
					Check: check{
						And: []check{
							{
								ExpectedStatus: 204,
								URL:            "https://www.gstatic.com/generate_204",
							},
							{
								Regex:          "loc=NL",
								ExpectedStatus: 200,
								URL:            "https://icanhazip.com/cdn-cgi/trace",
							},
						},
					},
					SkipSameEndpoint: true,
					Timeout:          200,
					RegexTimeout:     defaultRegexTimeoutMs,
					BodyLimit:        defaultBodyLimit,
				},
				Mihomo: mihomoLayerConfig{
					map[string]any{
						"type": "url-test",
					},
				},
				Count: 5,
				Name:  "Layer 2",
				Sources: []sourceConfig{
					{
						TlsSkip: false,
						URL:     "https://example.com/subscription.txt",
					},
				},
			},
		},
		MihomoOutput: map[string]any{},
	}
}
