// internal/registry/healthcheck.go
package registry

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

type HealthPoller struct {
	svc      *Service
	log      *slog.Logger
	interval time.Duration
	client   *http.Client

	// failCounts tracks consecutive failures per service ID
	mu         sync.Mutex
	failCounts map[string]int
}

func NewHealthPoller(svc *Service, log *slog.Logger, interval time.Duration) *HealthPoller {
	return &HealthPoller{
		svc:        svc,
		log:        log,
		interval:   interval,
		failCounts: make(map[string]int),
		client:     &http.Client{Timeout: 5 * time.Second},
	}
}

func (p *HealthPoller) Start(ctx context.Context) {
	go p.loop(ctx)
}

func (p *HealthPoller) loop(ctx context.Context) {
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	p.log.Info("health poller started", slog.Duration("interval", p.interval))
	for {
		select {
		case <-ctx.Done():
			p.log.Info("health poller stopped")
			return
		case <-ticker.C:
			p.checkAll(ctx)
		}
	}
}

func (p *HealthPoller) checkAll(ctx context.Context) {
	rows, err := p.svc.db.Query(ctx, `
		SELECT id, name, upstream_url, health_path, health_fail_threshold
		FROM services WHERE is_active = true
	`)
	if err != nil {
		p.log.Error("health poller: query failed", slog.String("error", err.Error()))
		return
	}
	defer rows.Close()

	type svcRow struct {
		id, name, upstreamURL, healthPath string
		threshold                         int
	}
	var services []svcRow
	for rows.Next() {
		var r svcRow
		if err := rows.Scan(&r.id, &r.name, &r.upstreamURL,
			&r.healthPath, &r.threshold); err != nil {
			continue
		}
		services = append(services, r)
	}

	for _, svc := range services {
		go p.checkOne(ctx, svc.id, svc.name, svc.upstreamURL,
			svc.healthPath, svc.threshold)
	}
}

func (p *HealthPoller) checkOne(ctx context.Context,
	id, name, upstreamURL, healthPath string, threshold int) {

	url := strings.TrimRight(upstreamURL, "/") + healthPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return
	}

	resp, err := p.client.Do(req)
	healthy := err == nil && resp.StatusCode < 500
	if err == nil {
		resp.Body.Close()
	}

	if healthy {
		// Reset failure count on success
		p.mu.Lock()
		if p.failCounts[id] > 0 {
			p.log.Info("health check recovered",
				slog.String("service", name),
				slog.Int("after_failures", p.failCounts[id]),
			)
		}
		p.failCounts[id] = 0
		p.mu.Unlock()
		return
	}

	// Unhealthy — increment counter
	p.mu.Lock()
	p.failCounts[id]++
	count := p.failCounts[id]
	p.mu.Unlock()

	status := "unreachable"
	if err == nil {
		status = fmt.Sprintf("%d", resp.StatusCode)
	}

	p.log.Warn("health check failed",
		slog.String("service", name),
		slog.String("status", status),
		slog.Int("consecutive_failures", count),
		slog.Int("threshold", threshold),
	)

	// Only deactivate after reaching the threshold
	if count < threshold {
		p.log.Info("health check: below threshold, waiting",
			slog.String("service", name),
			slog.Int("failures", count),
			slog.Int("threshold", threshold),
		)
		return
	}

	// Threshold reached — deactivate
	_, dbErr := p.svc.db.Exec(ctx,
		"UPDATE services SET is_active = false WHERE id = $1", id)
	if dbErr != nil {
		p.log.Error("health poller: deactivate failed",
			slog.String("service", name),
			slog.String("error", dbErr.Error()))
		return
	}

	if err := p.svc.reloadRouteTable(ctx); err != nil {
		p.log.Error("health poller: reload failed",
			slog.String("error", err.Error()))
		return
	}

	// Reset counter after deactivation
	p.mu.Lock()
	p.failCounts[id] = 0
	p.mu.Unlock()

	p.log.Warn("service deactivated by health poller",
		slog.String("service", name),
		slog.Int("consecutive_failures", count),
	)
}