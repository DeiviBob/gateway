// internal/pipeline/circuitbreaker_test.go
package pipeline_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/deivi/gateway/internal/pipeline"
)

func TestCircuitBreaker_OpenAfterThreshold(t *testing.T) {
	cb := pipeline.NewCircuitBreakerForTest(3, time.Second)

	assert.True(t, cb.Allow(), "should allow before threshold")
	cb.RecordFailure()
	assert.True(t, cb.Allow())
	cb.RecordFailure()
	assert.True(t, cb.Allow())
	cb.RecordFailure() // 3rd failure — threshold reached

	assert.False(t, cb.Allow(), "should be open after threshold")
	assert.Equal(t, float64(1), cb.State(), "state should be OPEN")
}

func TestCircuitBreaker_ResetsOnSuccess(t *testing.T) {
	cb := pipeline.NewCircuitBreakerForTest(2, time.Second)
	cb.RecordFailure()
	cb.RecordFailure() // opens

	assert.False(t, cb.Allow(), "should be open")
}

func TestCircuitBreaker_HalfOpenAfterCooldown(t *testing.T) {
	cb := pipeline.NewCircuitBreakerForTest(1, 50*time.Millisecond)
	cb.RecordFailure() // opens

	assert.False(t, cb.Allow(), "should be open")

	time.Sleep(60 * time.Millisecond) // wait for cooldown

	assert.True(t, cb.Allow(), "should allow probe in half-open")
	assert.Equal(t, float64(2), cb.State(), "state should be HALF-OPEN")
}

func TestCircuitBreaker_ClosesAfterSuccessfulProbe(t *testing.T) {
	cb := pipeline.NewCircuitBreakerForTest(1, 50*time.Millisecond)
	cb.RecordFailure() // opens
	time.Sleep(60 * time.Millisecond)
	cb.Allow() // half-open
	cb.RecordSuccess() // closes

	assert.True(t, cb.Allow(), "should be closed after successful probe")
	assert.Equal(t, float64(0), cb.State(), "state should be CLOSED")
}