package observability

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const deliveryFamily = "fi_fhir_delivery_attempts_total"

// TestDeliveryOutcomesArePublishedAtZero pins the registration contract the
// climb's delivery ratio depends on: every outcome exists from the first scrape,
// and the family never grows beyond the closed set.
func TestDeliveryOutcomesArePublishedAtZero(t *testing.T) {
	metrics := NewMetrics("test")

	counts := deliveryCounts(t, metrics)
	if len(counts) != len(DeliveryOutcomes()) {
		t.Fatalf("%s has %d series at startup, want %d: %v", deliveryFamily, len(counts), len(DeliveryOutcomes()), counts)
	}
	for _, outcome := range DeliveryOutcomes() {
		value, ok := counts[string(outcome)]
		if !ok {
			t.Fatalf("outcome %q is not published at startup", outcome)
		}
		if value != 0 {
			t.Fatalf("outcome %q starts at %v, want 0", outcome, value)
		}
	}

	// An outcome outside the closed set is charged to error, not added as a
	// seventh series, and a known one moves only its own series.
	metrics.RecordDeliveryAttempt(Outcome("Patient/123"))
	metrics.RecordDeliveryAttempt(OutcomeDelivered)
	counts = deliveryCounts(t, metrics)
	if len(counts) != len(DeliveryOutcomes()) {
		t.Fatalf("%s grew to %d series: %v", deliveryFamily, len(counts), counts)
	}
	if counts[string(OutcomeError)] != 1 || counts[string(OutcomeDelivered)] != 1 {
		t.Fatalf("counts after one unknown and one delivered = %v", counts)
	}
}

// TestDeliveryOutcomesAreKnownAndDistinct keeps the closed set inside the
// global label allowlist, and keeps the exported accessor from aliasing it.
func TestDeliveryOutcomesAreKnownAndDistinct(t *testing.T) {
	seen := map[Outcome]bool{}
	for _, outcome := range DeliveryOutcomes() {
		if !KnownOutcome(string(outcome)) {
			t.Fatalf("delivery outcome %q is outside the label allowlist", outcome)
		}
		if seen[outcome] {
			t.Fatalf("delivery outcome %q is listed twice", outcome)
		}
		seen[outcome] = true
	}
	mutated := DeliveryOutcomes()
	mutated[0] = Outcome("mutated")
	if DeliveryOutcomes()[0] == Outcome("mutated") {
		t.Fatal("DeliveryOutcomes returned the package slice rather than a copy")
	}
}

// TestDeliverySuccessRatioMath evaluates the climb summit's definition over the
// gathered counters: delivered over every non-idle cycle. It is the same
// arithmetic the PromQL expression performs on increase(), applied to a fresh
// registry where increase equals the counter value.
func TestDeliverySuccessRatioMath(t *testing.T) {
	record := func(metrics *Metrics, outcome Outcome, n int) {
		for i := 0; i < n; i++ {
			metrics.RecordDeliveryAttempt(outcome)
		}
	}

	t.Run("idle polls are excluded and every other outcome counts against", func(t *testing.T) {
		metrics := NewMetrics("test")
		record(metrics, OutcomeIdle, 5000)
		record(metrics, OutcomeDelivered, 194)
		record(metrics, OutcomeRetried, 3)
		record(metrics, OutcomeFailed, 1)
		record(metrics, OutcomeRejected, 1)
		record(metrics, OutcomeError, 1)

		got := deliverySuccessRatio(deliveryCounts(t, metrics))
		if want := 194.0 / 200.0; math.Abs(got-want) > 1e-12 {
			t.Fatalf("ratio = %v, want %v", got, want)
		}
	})

	t.Run("only idle polls is undefined, not 0 and not 1", func(t *testing.T) {
		metrics := NewMetrics("test")
		record(metrics, OutcomeIdle, 259825)
		if got := deliverySuccessRatio(deliveryCounts(t, metrics)); !math.IsNaN(got) {
			t.Fatalf("ratio with no deliveries = %v, want NaN so Climbs reads unavailable", got)
		}
	})

	t.Run("all delivered is exactly 1", func(t *testing.T) {
		metrics := NewMetrics("test")
		record(metrics, OutcomeDelivered, 7)
		record(metrics, OutcomeIdle, 70)
		if got := deliverySuccessRatio(deliveryCounts(t, metrics)); got != 1 {
			t.Fatalf("ratio = %v, want 1", got)
		}
	})
}

// TestClimbSummitSelectsRegisteredSeries reads the repository's .loom/climb.yaml
// and requires every fi_fhir_ name it selects to be a family a fresh registry
// already exposes, so renaming or un-initialising a series fails here instead
// of turning the climb page's summit silently unavailable. It also pins the two
// label matchers deliverySuccessRatio mirrors.
func TestClimbSummitSelectsRegisteredSeries(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", ".loom", "climb.yaml"))
	if err != nil {
		t.Fatalf("read climb.yaml: %v", err)
	}
	climb := string(raw)

	names := regexp.MustCompile(`\bfi_fhir_[a-z0-9_]+`).FindAllString(climb, -1)
	if len(names) == 0 {
		t.Fatal("climb.yaml selects no fi_fhir_ series; the assertion would be vacuous")
	}

	families, err := NewMetrics("test").Registry().Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	exposed := map[string]bool{}
	for _, family := range families {
		exposed[family.GetName()] = true
	}
	for _, name := range names {
		if !exposed[name] {
			t.Fatalf("climb.yaml selects %s, which a fresh registry does not expose", name)
		}
	}

	compact := strings.Join(strings.Fields(climb), "")
	for _, selector := range []string{
		deliveryFamily + `{outcome="delivered"}`,
		deliveryFamily + `{outcome!="idle"}`,
	} {
		if !strings.Contains(compact, selector) {
			t.Fatalf("climb.yaml no longer selects %s; update deliverySuccessRatio to match", selector)
		}
	}
}

// deliverySuccessRatio mirrors the climb expression
// sum(delivered) / sum(outcome != "idle").
func deliverySuccessRatio(counts map[string]float64) float64 {
	var delivered, attempts float64
	for outcome, value := range counts {
		if outcome == string(OutcomeIdle) {
			continue
		}
		attempts += value
		if outcome == string(OutcomeDelivered) {
			delivered += value
		}
	}
	return delivered / attempts
}

func deliveryCounts(t *testing.T, metrics *Metrics) map[string]float64 {
	t.Helper()
	families, err := metrics.Registry().Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	counts := map[string]float64{}
	for _, family := range families {
		if family.GetName() != deliveryFamily {
			continue
		}
		for _, metric := range family.GetMetric() {
			outcome := ""
			for _, label := range metric.GetLabel() {
				if label.GetName() == "outcome" {
					outcome = label.GetValue()
				}
			}
			counts[outcome] = metric.GetCounter().GetValue()
		}
	}
	return counts
}
