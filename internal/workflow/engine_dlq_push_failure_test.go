package workflow

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// failingPushDLQ is a DLQ whose Push always fails. Its error quotes the event
// ID, the way a real store might quote the record it could not write.
type failingPushDLQ struct {
	*MemoryDLQ
}

func (q *failingPushDLQ) Push(event *FailedEvent) error {
	return errors.New("dlq store unavailable while writing " + event.ID)
}

func newDLQPushTestEngine(t *testing.T, dlq DeadLetterQueue) (*Engine, *InMemoryMetrics) {
	t.Helper()
	engine, err := NewEngine(&Workflow{
		Name: "dlq_push_failure",
		Routes: []Route{{
			Name:    "lab_route",
			Filter:  Filter{EventType: StringOrSlice{"lab_result"}},
			Actions: []Action{{Type: "always_fails", Config: map[string]string{}}},
		}},
	})
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}
	engine.RegisterAction("always_fails", ActionHandlerFunc(func(event interface{}, config map[string]string) error {
		return errors.New("connection refused")
	}))
	metrics := NewInMemoryMetrics()
	engine.SetMetrics(metrics)
	engine.SetDLQ(dlq)
	return engine, metrics
}

// captureStdout runs fn with os.Stdout redirected to a pipe and returns what
// was written.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	w.Close()
	return <-done
}

// captureSlog points the default slog logger at a buffer for the test.
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(orig) })
	return &buf
}

func TestEngineDLQPushFailureIsCountedAndLogged(t *testing.T) {
	engine, metrics := newDLQPushTestEngine(t, &failingPushDLQ{NewMemoryDLQ()})
	logs := captureSlog(t)

	event := map[string]interface{}{
		"type":   "lab_result",
		"source": "test",
		"patient": map[string]interface{}{
			"mrn": "MRN-SENTINEL-7731",
		},
	}

	var result *Result
	stdout := captureStdout(t, func() {
		result = engine.Process(event)
	})

	if !result.HasErrors() {
		t.Fatal("expected the failing action to be reported")
	}
	if stdout != "" {
		t.Errorf("expected nothing on stdout, got %q", stdout)
	}

	key := "lab_route:always_fails:connection_error"
	if got := metrics.GetCounter("dlq_push_failed", key); got != 1 {
		t.Errorf("dlq_push_failed[%s] = %d, want 1", key, got)
	}
	if got := len(metrics.Snapshot().DLQPushed); got != 0 {
		t.Errorf("expected no dlq_pushed entries, got %d", got)
	}
	if got := metrics.DLQDepth(); got != 0 {
		t.Errorf("DLQDepth() = %d, want 0", got)
	}

	line := logs.String()
	for _, want := range []string{
		`"level":"WARN"`,
		`"route_name":"lab_route"`,
		`"action_type":"always_fails"`,
		`"error_type":"connection_error"`,
		`"error":"dlq store unavailable while writing `,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("log line missing %s: %s", want, line)
		}
	}
	for _, forbidden := range []string{"MRN-SENTINEL-7731", "lab_result", `"event"`, `"id"`} {
		if strings.Contains(line, forbidden) {
			t.Errorf("log line carries event content %q: %s", forbidden, line)
		}
	}
	if n := strings.Count(strings.TrimSpace(line), "\n") + 1; n != 1 {
		t.Errorf("expected exactly one log line, got %d: %s", n, line)
	}
}

func TestEngineDLQPushSuccessIsNotCountedAsFailure(t *testing.T) {
	dlq := NewMemoryDLQ()
	engine, metrics := newDLQPushTestEngine(t, dlq)
	logs := captureSlog(t)

	engine.Process(map[string]interface{}{"type": "lab_result", "source": "test"})

	key := "lab_route:always_fails:connection_error"
	if got := metrics.GetCounter("dlq_pushed", key); got != 1 {
		t.Errorf("dlq_pushed[%s] = %d, want 1", key, got)
	}
	if got := len(metrics.Snapshot().DLQPushFailed); got != 0 {
		t.Errorf("expected no dlq_push_failed entries, got %d", got)
	}
	if dlq.Len() != 1 {
		t.Errorf("dlq.Len() = %d, want 1", dlq.Len())
	}
	if logs.Len() != 0 {
		t.Errorf("expected no log output on a successful push, got %s", logs.String())
	}
}
