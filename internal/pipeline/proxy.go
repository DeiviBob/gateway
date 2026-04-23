// internal/pipeline/proxy.go
package pipeline

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"crypto/sha1"
	"encoding/base64"
	"net"

	"github.com/deivi/gateway/internal/metrics"
)

var httpClient = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        200,
		MaxIdleConnsPerHost: 20,
		IdleConnTimeout:     90 * time.Second,
	},
}

// Proxy forwards the request upstream with retry and circuit breaking.
// It is always the last middleware in the chain.
// internal/pipeline/proxy.go
func Proxy(cbr *CircuitBreakerRegistry, m *metrics.Metrics) Middleware {
	return func(ctx *RequestContext, next func()) {
		cb := cbr.Get(
			ctx.Route.ServiceID,
			ctx.Route.CBMaxFailures,
			time.Duration(ctx.Route.CBCooldownSeconds)*time.Second,
		)

		if !cb.Allow() {
			http.Error(ctx.Writer, "service unavailable", http.StatusServiceUnavailable)
			ctx.Aborted = true
			return
		}

		if isWebSocketRequest(ctx.Request) {
			if err := proxyWebSocket(ctx); err != nil {
				cb.RecordFailure()
				m.CircuitBreaker.WithLabelValues(ctx.Route.ServiceName).Set(cb.State())
				http.Error(ctx.Writer, "websocket proxy failed: "+err.Error(),
					http.StatusBadGateway)
				ctx.Aborted = true
			}
			return
		}

		resp, err := doWithRetry(ctx)

		// Report circuit breaker state after every attempt
		m.CircuitBreaker.WithLabelValues(ctx.Route.ServiceName).Set(cb.State())

		if err != nil {
			cb.RecordFailure()
			m.CircuitBreaker.WithLabelValues(ctx.Route.ServiceName).Set(cb.State())
			http.Error(ctx.Writer, "upstream unavailable", http.StatusBadGateway)
			ctx.Aborted = true
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode >= 500 {
			cb.RecordFailure()
		} else {
			cb.RecordSuccess()
		}
		m.CircuitBreaker.WithLabelValues(ctx.Route.ServiceName).Set(cb.State())

		for k, vv := range resp.Header {
			for _, v := range vv {
				ctx.Writer.Header().Add(k, v)
			}
		}

		ctx.Writer.Header().Set("X-Request-ID", ctx.RequestID)
		ctx.Writer.WriteHeader(resp.StatusCode)
		io.Copy(ctx.Writer, resp.Body)
	}
}

// doWithRetry attempts the upstream call up to route.RetryCount times.
// It only retries on network errors or 502/503/504 — never on 4xx.
// Backoff: 50ms, 100ms, 200ms (doubles each attempt).
func doWithRetry(ctx *RequestContext) (*http.Response, error) {
	maxAttempts := ctx.Route.RetryCount + 1 // RetryCount=2 means 3 total attempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	backoff := 50 * time.Millisecond
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(backoff)
			backoff *= 2
		}

		resp, err := doRequest(ctx)
		if err != nil {
			// Network error — retry
			lastErr = err
			continue
		}

		// 4xx — client error, retrying won't help
		if resp.StatusCode < 500 {
			return resp, nil
		}

		// 502, 503, 504 — upstream is struggling, retry
		if resp.StatusCode == http.StatusBadGateway ||
			resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout {
			resp.Body.Close()
			lastErr = fmt.Errorf("upstream returned %d", resp.StatusCode)
			continue
		}

		// Any other 5xx (500, 501, 505...) — don't retry, return as-is
		return resp, nil
	}

	return nil, fmt.Errorf("all %d attempts failed: %w", maxAttempts, lastErr)
}

var sharedTransport = &http.Transport{
    MaxIdleConns:        200,
    MaxIdleConnsPerHost: 20,
    IdleConnTimeout:     90 * time.Second,
}

func doRequest(ctx *RequestContext) (*http.Response, error) {
    upstreamURL := buildUpstreamURL(ctx)

    req, err := http.NewRequestWithContext(
        ctx.Request.Context(),
        ctx.Request.Method,
        upstreamURL,
        ctx.Request.Body,
    )
    if err != nil {
        return nil, err
    }

    req.Header = ctx.UpstreamHeaders.Clone()
    req.Header.Set("X-Forwarded-For", ctx.Request.RemoteAddr)
    req.Header.Set("X-Forwarded-Host", ctx.Request.Host)
    req.Header.Set("X-Forwarded-Proto", scheme(ctx.Request))
    removeHopByHop(req.Header)

    // Use the route's configured timeout — fall back to 5s if not set
    timeout := time.Duration(ctx.Route.TimeoutMs) * time.Millisecond
    if timeout <= 0 {
        timeout = 5 * time.Second
    }

    // Share the transport (connection pool) but set timeout per request
    client := &http.Client{
        Timeout:   timeout,
        Transport: sharedTransport,
    }

    resp, err := client.Do(req)
    if err != nil {
        return nil, err
    }

    return resp, nil
}

func buildUpstreamURL(ctx *RequestContext) string {
	path := ctx.Request.URL.Path
	if ctx.Route.StripPrefix {
		prefix := staticPrefix(ctx.Route.PathPattern)
		path = strings.TrimPrefix(path, prefix)
		if path == "" {
			path = "/"
		} else if path[0] != '/' {
			path = "/" + path
		}
	}

	upstream := strings.TrimRight(ctx.Route.NextUpstream(), "/")
	query := ""
	if ctx.Request.URL.RawQuery != "" {
		query = "?" + ctx.Request.URL.RawQuery
	}
	return fmt.Sprintf("%s%s%s", upstream, path, query)
}

var hopByHopHeaders = []string{
	"Connection", "Proxy-Connection", "Keep-Alive",
	"Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

func removeHopByHop(h http.Header) {
	for _, k := range hopByHopHeaders {
		h.Del(k)
	}
}

func scheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func staticPrefix(pattern string) string {
	if idx := strings.IndexByte(pattern, '{'); idx != -1 {
		return pattern[:idx]
	}
	return pattern
}

// isWebSocketRequest checks if the request is a WebSocket upgrade.
func isWebSocketRequest(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

// proxyWebSocket handles WebSocket upgrade requests.
// Uses TCP hijacking to create a bidirectional tunnel between
// the client and the upstream service.
func proxyWebSocket(ctx *RequestContext) error {
	upstreamURL := buildUpstreamURL(ctx)

	// Convert http:// to ws:// and https:// to wss://
	wsURL := strings.Replace(upstreamURL, "http://", "ws://", 1)
	wsURL = strings.Replace(wsURL, "https://", "wss://", 1)

	// Dial the upstream WebSocket
	upstreamConn, resp, err := websocketDial(ctx.Request.Context(), wsURL,
		ctx.Request.Header)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("upstream websocket dial failed: %d", resp.StatusCode)
		}
		return fmt.Errorf("upstream websocket dial failed: %w", err)
	}
	defer upstreamConn.Close()

	// Hijack the client connection to get raw TCP access
	hijacker, ok := ctx.Writer.(http.Hijacker)
	if !ok {
		return fmt.Errorf("response writer does not support hijacking")
	}

	clientConn, _, err := hijacker.Hijack()
	if err != nil {
		return fmt.Errorf("hijack failed: %w", err)
	}
	defer clientConn.Close()

	// Send the upgrade response to the client
	fmt.Fprintf(clientConn,
		"HTTP/1.1 101 Switching Protocols\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Accept: %s\r\n\r\n",
		computeWebSocketAccept(ctx.Request.Header.Get("Sec-WebSocket-Key")))

	// Bidirectional copy between client and upstream
	errc := make(chan error, 2)
	go func() {
		_, err := io.Copy(upstreamConn, clientConn)
		errc <- err
	}()
	go func() {
		_, err := io.Copy(clientConn, upstreamConn)
		errc <- err
	}()
	<-errc
	return nil
}

func websocketDial(ctx context.Context, url string, headers http.Header) (net.Conn, *http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, nil, err
	}
	// Copy relevant headers
	for _, h := range []string{"Sec-WebSocket-Key", "Sec-WebSocket-Version",
		"Sec-WebSocket-Extensions", "Sec-WebSocket-Protocol"} {
		if v := headers.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")

	// Use a plain TCP dialer — not the shared httpClient
	dialer := &net.Dialer{}
	host := req.URL.Host
	if req.URL.Scheme == "wss" {
		// TLS — for now just use plain connection
		// In production use tls.Dial
	}
	conn, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, nil, err
	}
	return conn, nil, nil
}

// computeWebSocketAccept computes the Sec-WebSocket-Accept header value.
func computeWebSocketAccept(key string) string {
	const magic = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	h := sha1.New()
	h.Write([]byte(key + magic))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}