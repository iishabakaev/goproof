// Package plugin registers GoProof with the golangci-lint module plugin system.
package plugin

import (
	"fmt"
	"time"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"

	"github.com/iishabakaev/goproof/internal/analyzer"
)

func init() {
	register.Plugin("goproof", newPlugin)
}

type plugin struct {
	budget time.Duration
}

func newPlugin(raw any) (register.LinterPlugin, error) {
	settings, err := register.DecodeSettings[map[string]any](raw)
	if err != nil {
		return nil, fmt.Errorf("goproof settings: %w", err)
	}
	for key := range settings {
		if key != "budget" {
			return nil, fmt.Errorf("goproof: unknown setting %q", key)
		}
	}
	value, ok := settings["budget"]
	if !ok {
		return plugin{budget: 30 * time.Second}, nil
	}
	s, ok := value.(string)
	if !ok {
		return nil, fmt.Errorf("goproof: budget must be a duration string, e.g. 30s")
	}
	budget, err := time.ParseDuration(s)
	if err != nil {
		return nil, fmt.Errorf("goproof: budget: %w", err)
	}
	if budget < 0 {
		return nil, fmt.Errorf("goproof: budget must be non-negative")
	}
	return plugin{budget: budget}, nil
}

func (p plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) {
	return []*analysis.Analyzer{analyzer.New(p.budget, nil)}, nil
}

func (plugin) GetLoadMode() string {
	return register.LoadModeTypesInfo
}
