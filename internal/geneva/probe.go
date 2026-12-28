package geneva

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"
)

type vpnDial func(context.Context, Key) (net.Conn, error)

// Every probe uses an independent pinned connection, including the TLS handshake.
// Supplying the host only to HTTP/TLS prevents a second DNS lookup.
func probe(ctx context.Context, k Key, valid func(Key) bool, vpn vpnDial, mark, base int) outcome {
	if ctx.Err() != nil || !valid(k) {
		return unknown
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384, DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
		if ctx.Err() != nil || !valid(k) {
			return nil, context.Canceled
		}
		if vpn != nil {
			return vpn(ctx, k)
		}
		for port := base; ; port++ {
			c, err := markedDial(ctx, k, mark, port)
			if base == 0 || port == base+63 || !errors.Is(err, syscall.EADDRINUSE) {
				return c, err
			}
		}
	}}
	defer transport.CloseIdleConnections()
	scheme := "https"
	if k.Addr.Port() == 80 {
		scheme = "http"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", scheme+"://"+k.Host+"/", nil)
	if err != nil {
		return unknown
	}
	req.Header.Set("Range", "bytes=0-65535")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return transportError(err)
	}
	defer resp.Body.Close()
	if statusCode(resp.StatusCode) != success {
		return statusCode(resp.StatusCode)
	}
	if _, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 65536)); err != nil {
		return transportError(err)
	}
	return success
}
