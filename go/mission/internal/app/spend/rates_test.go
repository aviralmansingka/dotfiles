package spend

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/usage"
)

func TestRatesPriceEveryTokenKindPerMillion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rates.yaml")
	os.WriteFile(path, []byte(`models:
  model-a: {input: 2, output: 10, cache_read: 0.5, cache_write: 4}
  model-a-long: {input: 3, output: 30, cache_read: 1, cache_write: 6}
`), 0o600)
	rs, err := LoadRates(path)
	if err != nil {
		t.Fatal(err)
	}
	turn := usage.Turn{Model: "model-a", Input: 1_000_000, Output: 100_000, CacheRead: 2_000_000, CacheWrite: 500_000, HarnessCost: 9}
	p := rs.Price(turn)
	if p.Basis != Rated || math.Abs(p.USD-(2+1+1+2)) > 1e-9 {
		t.Fatalf("the rate table wins over the harness's own cost: %+v", p)
	}
	for model, want := range map[string]float64{"model-a-long-2026": 3, "provider/model-a": 2, "model-a-20261201": 2} {
		r, ok := rs.For(model)
		if !ok || r.Input != want {
			t.Errorf("%s: got %+v %v, want input rate %v (exact, then without a provider, then the longest prefix)", model, r, ok, want)
		}
	}
}

func TestATurnWithoutARateFallsBackToTheHarnessCostOrStaysUnpriced(t *testing.T) {
	rs := Rates{}
	if p := rs.Price(usage.Turn{Model: "gpt-x", HarnessCost: 0.4}); p.Basis != HarnessPriced || p.USD != 0.4 {
		t.Fatalf("pi's own cost is used when no rate is set: %+v", p)
	}
	if p := rs.Price(usage.Turn{Model: "claude-x", Input: 10}); p.Basis != Unpriced || p.USD != 0 {
		t.Fatalf("a model with no rate and no harness cost is unpriced, not free: %+v", p)
	}
}

func TestMissingRatesFileIsEmptyAndANegativeRateIsRefused(t *testing.T) {
	rs, err := LoadRates(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil || len(rs) != 0 {
		t.Fatalf("no file means no rates: %v %v", rs, err)
	}
	path := filepath.Join(t.TempDir(), "rates.yaml")
	os.WriteFile(path, []byte("models:\n  m: {input: -1}\n"), 0o600)
	if _, err := LoadRates(path); err == nil {
		t.Fatal("a negative rate is an error")
	}
}
