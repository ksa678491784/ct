package ct

import (
	"context"
	"crypto/tls"
	"net/http"
	"time"
)

type fetchClient struct {
	ctx      context.Context
	skipCert bool
	timeout  time.Duration
	url      string
}

func (r fetchClient) do(customize func(*http.Client, *http.Transport)) (*http.Response, error) {
	client := http.Client{
		Timeout: r.timeout,
	}
	transport := http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: r.skipCert,
		},
	}
	if customize != nil {
		customize(&client, &transport)
	}
	client.Transport = &transport

	req, err := http.NewRequestWithContext(r.ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}
