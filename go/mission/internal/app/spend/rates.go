package spend

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/ports/usage"
)

type Rate struct {
	Input      float64 `yaml:"input"`
	Output     float64 `yaml:"output"`
	CacheRead  float64 `yaml:"cache_read"`
	CacheWrite float64 `yaml:"cache_write"`
}

type Rates map[string]Rate

type Basis int

const (
	Unpriced Basis = iota
	Rated
	HarnessPriced
)

type Price struct {
	USD   float64
	Basis Basis
}

func RatesPath() string {
	if p := os.Getenv("MISSION_RATES"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "mission", "rates.yaml")
}

func LoadRates(path string) (Rates, error) {
	if path == "" {
		return Rates{}, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Rates{}, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Models Rates `yaml:"models"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for model, r := range doc.Models {
		if r.Input < 0 || r.Output < 0 || r.CacheRead < 0 || r.CacheWrite < 0 {
			return nil, fmt.Errorf("%s: model %s has a negative rate", path, model)
		}
	}
	if doc.Models == nil {
		doc.Models = Rates{}
	}
	return doc.Models, nil
}

func (rs Rates) For(model string) (Rate, bool) {
	if model == "" {
		return Rate{}, false
	}
	if r, ok := rs[model]; ok {
		return r, true
	}
	if i := strings.LastIndexByte(model, '/'); i >= 0 {
		return rs.For(model[i+1:])
	}
	best, found := "", false
	for name := range rs {
		if strings.HasPrefix(model, name) && len(name) > len(best) {
			best, found = name, true
		}
	}
	return rs[best], found
}

func (rs Rates) Price(t usage.Turn) Price {
	if r, ok := rs.For(t.Model); ok {
		usd := (float64(t.Input)*r.Input + float64(t.Output)*r.Output + float64(t.CacheRead)*r.CacheRead + float64(t.CacheWrite)*r.CacheWrite) / 1e6
		return Price{USD: usd, Basis: Rated}
	}
	if t.HarnessCost > 0 {
		return Price{USD: t.HarnessCost, Basis: HarnessPriced}
	}
	return Price{}
}
