// internal/pipeline/circuitbreaker.go
package pipeline

import (
	"errors"
	"sync"
	"time"
)

type cbState int

const (
	cbClosed   cbState = iota // normal — requests flow through
	cbOpen                    // dead — fail fast
	cbHalfOpen                // recovery probe — let one request through
)

var ErrCircuitOpen = errors.New("circuit breaker open: upstream unavailable")

// CircuitBreaker tracks failure rate per upstream service.
// One breaker per service name, shared across all requests to that service.
type CircuitBreaker struct {
	mu          sync.Mutex
	state       cbState
	failures    int
	lastFailure time.Time

	// Thresholds — tune these per environment
	maxFailures int           // failures before opening
	cooldown    time.Duration // how long to stay open before probing
}

func newCircuitBreaker(maxFailures int, cooldown time.Duration) *CircuitBreaker {
	return &CircuitBreaker{
		maxFailures: maxFailures,
		cooldown:    cooldown,
	}
}

// Allow returns true if the request should proceed to the upstream.
func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case cbClosed:
		return true

	case cbOpen:
		// Check if cooldown has passed — if so, move to half-open
		if time.Since(cb.lastFailure) >= cb.cooldown {
			cb.state = cbHalfOpen
			return true // let one probe through
		}
		return false // still open, fail fast

	case cbHalfOpen:
		// Only one probe at a time — subsequent requests fail fast
		// until the probe result comes back
		return false
	}
	return false
}

// RecordSuccess resets the breaker — service has recovered.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.state = cbClosed
	cb.failures = 0
}

// RecordFailure increments the failure count and opens the circuit
// if the threshold is reached.
func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failures++
	cb.lastFailure = time.Now()
	if cb.failures >= cb.maxFailures || cb.state == cbHalfOpen {
		cb.state = cbOpen
	}
}

// CircuitBreakerRegistry holds one breaker per service.
// Safe for concurrent use.
type CircuitBreakerRegistry struct {
	mu       sync.RWMutex
	breakers map[string]*CircuitBreaker
}

func NewCircuitBreakerRegistry() *CircuitBreakerRegistry {
	return &CircuitBreakerRegistry{
		breakers: make(map[string]*CircuitBreaker),
	}
}

func (r *CircuitBreakerRegistry) Get(serviceID string, maxFailures int, cooldown time.Duration) *CircuitBreaker {
	r.mu.RLock()
	cb, ok := r.breakers[serviceID]
	r.mu.RUnlock()
	if ok {
		return cb
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if cb, ok = r.breakers[serviceID]; ok {
		return cb
	}
	cb = newCircuitBreaker(maxFailures, cooldown)
	r.breakers[serviceID] = cb
	return cb
}

func (cb *CircuitBreaker) State() float64 {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	switch cb.state {
	case cbOpen:
		return 1
	case cbHalfOpen:
		return 2
	default:
		return 0
	}
}

func NewCircuitBreakerForTest(maxFailures int, cooldown time.Duration) *CircuitBreaker {
	return newCircuitBreaker(maxFailures, cooldown)
}