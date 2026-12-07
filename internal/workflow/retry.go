package workflow

import (
	"fmt"
	"math"
	"time"
)

// maxRetryBackoff caps every retry wait, whatever the policy says.
const maxRetryBackoff = 24 * time.Hour

// validateRetryPolicy rejects retry settings that cannot be applied.
func validateRetryPolicy(policy RetryPolicy) error {
	switch {
	case policy.BackoffSeconds < 0:
		return fmt.Errorf("invalid backoffSeconds %d: must not be negative", policy.BackoffSeconds)
	case policy.MaxBackoffSeconds < 0:
		return fmt.Errorf("invalid maxBackoffSeconds %d: must not be negative", policy.MaxBackoffSeconds)
	case math.IsNaN(policy.BackoffMultiplier) || math.IsInf(policy.BackoffMultiplier, 0):
		return fmt.Errorf("invalid backoffMultiplier: must be a finite number")
	case policy.BackoffMultiplier != 0 && policy.BackoffMultiplier < 1:
		return fmt.Errorf("invalid backoffMultiplier %g: must be 0 (fixed) or at least 1", policy.BackoffMultiplier)
	case policy.BackoffMultiplier > 10:
		return fmt.Errorf("invalid backoffMultiplier %g: must be at most 10", policy.BackoffMultiplier)
	}
	return nil
}

// retryDelay is how long to wait before retrying after failed attempt number
// attempt (1 for the first failure). random returns a value in [0, 1) and is
// only used when the policy asks for jitter.
func retryDelay(policy RetryPolicy, attempt int, random func() float64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	seconds := float64(policy.BackoffSeconds)
	if policy.BackoffMultiplier > 1 {
		seconds *= math.Pow(policy.BackoffMultiplier, float64(attempt-1))
	}
	limit := maxRetryBackoff.Seconds()
	if policy.MaxBackoffSeconds > 0 {
		limit = math.Min(limit, float64(policy.MaxBackoffSeconds))
	}
	seconds = math.Min(seconds, limit) // also bounds +Inf from a large exponent
	if policy.Jitter && seconds > 0 {
		seconds = seconds/2 + random()*seconds/2
	}
	return time.Duration(seconds * float64(time.Second))
}
