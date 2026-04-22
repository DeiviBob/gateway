// internal/pipeline/proxy.go
package pipeline

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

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
		// Asegura que el path restante siempre empiece con /
		if path == "" {
			path = "/"
		} else if path[0] != '/' {
			path = "/" + path
    	}
	}

	upstream := strings.TrimRight(ctx.Route.UpstreamURL, "/")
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
