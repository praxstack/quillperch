//go:build !windows

package main

import (
	"context"
	"net"
	"net/http"
)

func keepAlive(c *http.Client) { c.Transport.(*http.Transport).DisableKeepAlives = false }

func controlTransport(path string) http.RoundTripper {
	return &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
}
