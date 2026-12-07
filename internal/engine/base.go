package engine

import (
	"strings"

	"github.com/go-resty/resty/v2"
)

type baseAdapter struct {
	meta    EngineMeta
	apiKey  string
	baseURL string
	client  *resty.Client
	authed  bool
}

func (b *baseAdapter) Meta() EngineMeta {
	return b.meta
}

func (b *baseAdapter) IsAuthenticated() bool {
	return b.authed && b.apiKey != ""
}

func (b *baseAdapter) SetProxy(proxyURL string) {
	if strings.TrimSpace(proxyURL) != "" {
		b.client.SetProxy(proxyURL)
	}
}

// SetHTTPOptions applies system-level User-Agent, retry policy, and engine timeout.
func (b *baseAdapter) SetHTTPOptions(opts HTTPOptions) {
	ConfigureResty(b.client, opts)
}
