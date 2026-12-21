package llm

import (
	"context"
	"errors"
	"math"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestDefaultRetryConfig(t *testing.T) {
	cfg := DefaultRetryConfig()

	if cfg.MaxRetries <= 0 {
		t.Error("MaxRetries should be positive")
	}
	if cfg.BaseDelay <= 0 {
		t.Error("BaseDelay should be positive")
	}
	if cfg.MaxDelay <= 0 {
		t.Error("MaxDelay should be positive")
	}
	if cfg.Jitter < 0 || cfg.Jitter > 1 {
		t.Error("Jitter should be between 0 and 1")
	}
}

func TestNewRetryer(t *testing.T) {
	t.Run("with config", func(t *testing.T) {
		cfg := RetryConfig{
			MaxRetries: 5,
			BaseDelay:  200 * time.Millisecond,
			MaxDelay:   10 * time.Second,
		}
		r := NewRetryer(cfg)

		if r == nil {
			t.Fatal("NewRetryer returned nil")
		}
		if r.config.MaxRetries != 5 {
			t.Errorf("MaxRetries = %v, want 5", r.config.MaxRetries)
		}
	})

	t.Run("zero values get defaults", func(t *testing.T) {
		cfg := RetryConfig{} // All zeros
		r := NewRetryer(cfg)

		if r.config.BaseDelay == 0 {
			t.Error("BaseDelay should have a default")
		}
		if r.config.MaxDelay == 0 {
			t.Error("MaxDelay should have a default")
		}
	})
}

func TestRetryerDo_Success(t *testing.T) {
	r := NewRetryer(DefaultRetryConfig())
	ctx := context.Background()

	calls := 0
	err := r.Do(ctx, func() error {
		calls++
		return nil
	})

	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if calls != 1 {
		t.Errorf("calls = %v, want 1", calls)
	}
}

func TestRetryerDo_RetryableError(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 3,
		BaseDelay:  10 * time.Millisecond,
		MaxDelay:   50 * time.Millisecond,
	}
	r := NewRetryer(cfg)
	ctx := context.Background()

	calls := 0
	testErr := errors.New("test error")

	err := r.Do(ctx, func() error {
		calls++
		if calls < 3 {
			return &RetryableError{Err: testErr}
		}
		return nil
	})

	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if calls != 3 {
		t.Errorf("calls = %v, want 3", calls)
	}
}

func TestRetryerDo_NonRetryableError(t *testing.T) {
	r := NewRetryer(DefaultRetryConfig())
	ctx := context.Background()

	calls := 0
	testErr := errors.New("non-retryable error")

	err := r.Do(ctx, func() error {
		calls++
		return testErr
	})

	if err != testErr {
		t.Errorf("error = %v, want %v", err, testErr)
	}
	if calls != 1 {
		t.Errorf("calls = %v, want 1 (no retries for non-retryable error)", calls)
	}
}

func TestRetryerDo_ExhaustedRetries(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 2,
		BaseDelay:  10 * time.Millisecond,
		MaxDelay:   50 * time.Millisecond,
	}
	r := NewRetryer(cfg)
	ctx := context.Background()

	calls := 0
	testErr := errors.New("always fails")

	err := r.Do(ctx, func() error {
		calls++
		return &RetryableError{Err: testErr}
	})

	if err != testErr {
		t.Errorf("error = %v, want %v", err, testErr)
	}
	// Initial call + 2 retries = 3 calls
	if calls != 3 {
		t.Errorf("calls = %v, want 3", calls)
	}
}

func TestRetryerDo_ContextCanceled(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 10,
		BaseDelay:  100 * time.Millisecond,
		MaxDelay:   1 * time.Second,
	}
	r := NewRetryer(cfg)
	ctx, cancel := context.WithCancel(context.Background())

	calls := 0
	err := r.Do(ctx, func() error {
		calls++
		if calls == 2 {
			cancel()
		}
		return &RetryableError{Err: errors.New("retry me")}
	})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if !errors.Is(err, ErrContextCanceled) {
		t.Errorf("error = %v, want ErrContextCanceled", err)
	}
}

func TestRetryerDo_ContextDeadline(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 10,
		BaseDelay:  100 * time.Millisecond,
		MaxDelay:   1 * time.Second,
	}
	r := NewRetryer(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err := r.Do(ctx, func() error {
		return &RetryableError{Err: errors.New("retry me")}
	})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("error = %v, want ErrTimeout", err)
	}
}

func TestRetryerBackoffDelay(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 5,
		BaseDelay:  100 * time.Millisecond,
		MaxDelay:   5 * time.Second,
		Jitter:     0, // No jitter for deterministic testing
	}
	r := NewRetryer(cfg)

	tests := []struct {
		attempt int
		wantMin time.Duration
		wantMax time.Duration
	}{
		{0, 100 * time.Millisecond, 100 * time.Millisecond},
		{1, 200 * time.Millisecond, 200 * time.Millisecond},
		{2, 400 * time.Millisecond, 400 * time.Millisecond},
		{3, 800 * time.Millisecond, 800 * time.Millisecond},
		{4, 1600 * time.Millisecond, 1600 * time.Millisecond},
		{5, 3200 * time.Millisecond, 3200 * time.Millisecond},
		{10, 5 * time.Second, 5 * time.Second}, // Clamped to MaxDelay
	}

	for _, tt := range tests {
		delay := r.backoffDelay(tt.attempt)
		if delay < tt.wantMin || delay > tt.wantMax {
			t.Errorf("backoffDelay(%d) = %v, want between %v and %v", tt.attempt, delay, tt.wantMin, tt.wantMax)
		}
	}
}

func TestRetryerBackoffDelayWithJitter(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 5,
		BaseDelay:  100 * time.Millisecond,
		MaxDelay:   5 * time.Second,
		Jitter:     0.5, // 50% jitter
	}
	r := NewRetryer(cfg)

	// With jitter, delays should vary but stay within bounds
	delays := make([]time.Duration, 10)
	for i := 0; i < 10; i++ {
		delays[i] = r.backoffDelay(2) // 400ms base
	}

	// Check that delays are within expected range (400ms +/- 50%)
	for _, d := range delays {
		if d < 200*time.Millisecond || d > 600*time.Millisecond {
			t.Errorf("delay with jitter = %v, should be between 200ms and 600ms", d)
		}
	}
}

func TestRetryableError(t *testing.T) {
	originalErr := errors.New("original error")
	retryable := &RetryableError{Err: originalErr}

	if retryable.Error() != originalErr.Error() {
		t.Errorf("Error() = %v, want %v", retryable.Error(), originalErr.Error())
	}

	unwrapped := retryable.Unwrap()
	if unwrapped != originalErr {
		t.Errorf("Unwrap() = %v, want %v", unwrapped, originalErr)
	}
}

func TestIsRetryable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
		{
			name: "plain error",
			err:  errors.New("plain error"),
			want: false,
		},
		{
			name: "retryable error",
			err:  &RetryableError{Err: errors.New("retryable")},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsRetryable(tt.err)
			if got != tt.want {
				t.Errorf("IsRetryable() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRetryerCircuitBreaker(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 0, // No retries, so failures immediately count
		BaseDelay:  10 * time.Millisecond,
		MaxDelay:   50 * time.Millisecond,
	}
	r := NewRetryer(cfg)
	r.failureThreshold = 3                 // Open after 3 failures
	r.resetTimeout = 50 * time.Millisecond // Short timeout for testing

	ctx := context.Background()
	testErr := errors.New("test error")

	// Generate failures to open the circuit
	for i := 0; i < 5; i++ {
		_ = r.Do(ctx, func() error {
			return testErr
		})
	}

	// Circuit should now be open
	if r.CircuitState() != "open" {
		t.Errorf("CircuitState() = %v, want open", r.CircuitState())
	}

	// Requests should fail immediately with circuit open
	err := r.Do(ctx, func() error {
		return nil // Would succeed, but circuit is open
	})
	if err != ErrCircuitOpen {
		t.Errorf("error = %v, want ErrCircuitOpen", err)
	}

	// Wait for reset timeout
	time.Sleep(60 * time.Millisecond)

	// Circuit should be half-open
	if r.CircuitState() != "half-open" {
		t.Errorf("CircuitState() = %v, want half-open", r.CircuitState())
	}

	// Successful request should close the circuit
	err = r.Do(ctx, func() error {
		return nil
	})
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if r.CircuitState() != "closed" {
		t.Errorf("CircuitState() = %v, want closed", r.CircuitState())
	}
}

func TestRetryerResetCircuit(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 0,
		BaseDelay:  10 * time.Millisecond,
		MaxDelay:   50 * time.Millisecond,
	}
	r := NewRetryer(cfg)
	r.failureThreshold = 2

	ctx := context.Background()

	// Generate failures
	for i := 0; i < 3; i++ {
		_ = r.Do(ctx, func() error {
			return errors.New("fail")
		})
	}

	if r.CircuitState() != "open" {
		t.Errorf("CircuitState() = %v, want open", r.CircuitState())
	}

	// Manual reset
	r.ResetCircuit()

	if r.CircuitState() != "closed" {
		t.Errorf("CircuitState() = %v, want closed after reset", r.CircuitState())
	}
}

func TestRetryerMetrics(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 2,
		BaseDelay:  10 * time.Millisecond,
		MaxDelay:   50 * time.Millisecond,
	}
	r := NewRetryer(cfg)
	ctx := context.Background()

	// Successful request
	_ = r.Do(ctx, func() error {
		return nil
	})

	// Failed request (non-retryable)
	_ = r.Do(ctx, func() error {
		return errors.New("fail")
	})

	// Request with retries
	var callCount int32
	_ = r.Do(ctx, func() error {
		count := atomic.AddInt32(&callCount, 1)
		if count < 3 {
			return &RetryableError{Err: errors.New("retry")}
		}
		return nil
	})

	if r.TotalRequests() < 3 {
		t.Errorf("TotalRequests() = %v, want >= 3", r.TotalRequests())
	}
	if r.FailedRequests() < 1 {
		t.Errorf("FailedRequests() = %v, want >= 1", r.FailedRequests())
	}
	if r.RetriedRequests() < 2 {
		t.Errorf("RetriedRequests() = %v, want >= 2", r.RetriedRequests())
	}
}

func TestDoWithRetryable(t *testing.T) {
	cfg := RetryConfig{
		MaxRetries: 2,
		BaseDelay:  10 * time.Millisecond,
		MaxDelay:   50 * time.Millisecond,
	}
	r := NewRetryer(cfg)
	ctx := context.Background()

	t.Run("network errors are retried", func(t *testing.T) {
		calls := 0
		err := r.DoWithRetryable(ctx, func() error {
			calls++
			if calls < 2 {
				return errors.New("connection refused")
			}
			return nil
		})

		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if calls != 2 {
			t.Errorf("calls = %v, want 2", calls)
		}
	})

	t.Run("non-network errors are not retried", func(t *testing.T) {
		calls := 0
		testErr := errors.New("business logic error")
		err := r.DoWithRetryable(ctx, func() error {
			calls++
			return testErr
		})

		if err != testErr {
			t.Errorf("error = %v, want %v", err, testErr)
		}
		if calls != 1 {
			t.Errorf("calls = %v, want 1", calls)
		}
	})
}

func TestIsNetworkError(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("normal error"), false},
		{errors.New("connection refused"), true},
		{errors.New("connection reset by peer"), true},
		{errors.New("no such host"), true},
		{errors.New("request timeout exceeded"), true},
		{errors.New("network is unreachable"), true},
		{errors.New("unexpected EOF"), true},
		{errors.New("broken pipe"), true},
	}

	for _, tt := range tests {
		got := isNetworkError(tt.err)
		if got != tt.want {
			errStr := "nil"
			if tt.err != nil {
				errStr = tt.err.Error()
			}
			t.Errorf("isNetworkError(%v) = %v, want %v", errStr, got, tt.want)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		value string
		want  time.Duration
	}{
		{"missing", "", 0},
		{"delta seconds", "2", 2 * time.Second},
		{"delta seconds with spaces", " 3 ", 3 * time.Second},
		{"zero", "0", 0},
		{"negative", "-5", 0},
		{"fractional", "1.5", 0},
		{"garbage", "soon", 0},
		{"http date in future", "Sat, 12 Dec 2026 10:00:30 GMT", 30 * time.Second},
		{"http date in past", "Sat, 12 Dec 2026 09:59:00 GMT", 0},
		{"overflowing seconds", "99999999999999999", time.Duration(math.MaxInt64)},
		{"out of int64 range", "999999999999999999999", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseRetryAfter(tt.value, now); got != tt.want {
				t.Errorf("parseRetryAfter(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

func TestClassifyAPIErrorRetryAfter(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		retryAfter    string
		wantRetryable bool
		want          time.Duration
	}{
		{"503 with Retry-After", http.StatusServiceUnavailable, "7", true, 7 * time.Second},
		{"503 without Retry-After", http.StatusServiceUnavailable, "", true, 0},
		{"429 with Retry-After", http.StatusTooManyRequests, "7", true, 7 * time.Second},
		{"500 ignores Retry-After", http.StatusInternalServerError, "7", true, 0},
		{"502 ignores Retry-After", http.StatusBadGateway, "7", true, 0},
		{"400 is not retryable", http.StatusBadRequest, "7", false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := http.Header{}
			if tt.retryAfter != "" {
				header.Set("Retry-After", tt.retryAfter)
			}
			apiErr := &APIError{StatusCode: tt.status}
			err := classifyAPIError(apiErr, header)

			var re *RetryableError
			if !tt.wantRetryable {
				if errors.As(err, &re) {
					t.Fatalf("classifyAPIError(%d) = %#v, want bare *APIError", tt.status, err)
				}
				if err != error(apiErr) {
					t.Errorf("classifyAPIError(%d) = %v, want the *APIError passed in", tt.status, err)
				}
				return
			}
			if !errors.As(err, &re) {
				t.Fatalf("classifyAPIError(%d) = %T, want *RetryableError", tt.status, err)
			}
			if re.RetryAfter != tt.want {
				t.Errorf("RetryAfter = %v, want %v", re.RetryAfter, tt.want)
			}
		})
	}

	t.Run("503 does not match ErrRateLimited", func(t *testing.T) {
		header := http.Header{}
		header.Set("Retry-After", "7")
		err := classifyAPIError(&APIError{StatusCode: http.StatusServiceUnavailable}, header)
		if errors.Is(err, ErrRateLimited) {
			t.Errorf("errors.Is(503, ErrRateLimited) = true, want false")
		}
	})
}

func TestRetryerRetryDelay(t *testing.T) {
	r := NewRetryer(RetryConfig{BaseDelay: 10 * time.Millisecond, MaxDelay: 50 * time.Millisecond})

	tests := []struct {
		name string
		err  error
		want time.Duration
	}{
		{"no Retry-After uses backoff", &RetryableError{Err: errors.New("x")}, 10 * time.Millisecond},
		{"shorter Retry-After keeps backoff", &RetryableError{Err: errors.New("x"), RetryAfter: time.Millisecond}, 10 * time.Millisecond},
		{"longer Retry-After wins", &RetryableError{Err: errors.New("x"), RetryAfter: 30 * time.Millisecond}, 30 * time.Millisecond},
		{"Retry-After capped at MaxDelay", &RetryableError{Err: errors.New("x"), RetryAfter: time.Hour}, 50 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := r.retryDelay(0, tt.err); got != tt.want {
				t.Errorf("retryDelay() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRetryerDo_RetryAfterCappedAtMaxDelay(t *testing.T) {
	r := NewRetryer(RetryConfig{MaxRetries: 2, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond})

	calls := 0
	start := time.Now()
	err := r.Do(context.Background(), func() error {
		calls++
		if calls < 3 {
			return &RetryableError{Err: errors.New("rate limited"), RetryAfter: time.Hour}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("Do() took %v, want each wait capped at MaxDelay (5ms)", elapsed)
	}
}

func TestWrapContextError(t *testing.T) {
	plain := errors.New("plain")
	if got := wrapContextError(plain); got != plain {
		t.Errorf("wrapContextError(plain) = %v, want unchanged", got)
	}
	if got := wrapContextError(nil); got != nil {
		t.Errorf("wrapContextError(nil) = %v, want nil", got)
	}

	canceled := wrapContextError(context.Canceled)
	if !errors.Is(canceled, ErrContextCanceled) || !errors.Is(canceled, context.Canceled) {
		t.Errorf("canceled = %v, want ErrContextCanceled and context.Canceled", canceled)
	}
	if errors.Is(canceled, ErrTimeout) {
		t.Errorf("canceled = %v must not satisfy ErrTimeout", canceled)
	}

	deadline := wrapContextError(context.DeadlineExceeded)
	if !errors.Is(deadline, ErrTimeout) || !errors.Is(deadline, context.DeadlineExceeded) {
		t.Errorf("deadline = %v, want ErrTimeout and context.DeadlineExceeded", deadline)
	}
	if again := wrapContextError(deadline); again != deadline {
		t.Errorf("wrapping twice = %v, want unchanged", again)
	}
}
