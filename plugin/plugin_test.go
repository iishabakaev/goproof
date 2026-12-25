package plugin

import (
	"strings"
	"testing"
	"time"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"
)

func TestRegistration(t *testing.T) {
	newPlugin, err := register.GetPlugin("goproof")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		settings map[string]any
		want     time.Duration
	}{
		{"omitted", nil, 30 * time.Second},
		{"empty", map[string]any{}, 30 * time.Second},
		{"immediate", map[string]any{"budget": "0s"}, 0},
		{"custom", map[string]any{"budget": "1.5s"}, 1500 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := newPlugin(tc.settings)
			if err != nil {
				t.Fatal(err)
			}
			if p != (plugin{budget: tc.want}) || p.GetLoadMode() != register.LoadModeTypesInfo {
				t.Fatalf("plugin %#v, mode %q, want budget %v and types info", p, p.GetLoadMode(), tc.want)
			}
			a, err := p.BuildAnalyzers()
			if err != nil || len(a) != 1 || a[0].Name != "goproof" {
				t.Fatalf("BuildAnalyzers() = %v, %v", a, err)
			}
			if err := analysis.Validate(a); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInvalidSettings(t *testing.T) {
	for _, tc := range []struct {
		settings any
		want     string
	}{
		{map[string]any{"budget": "1s", "other": true}, "other"},
		{map[string]any{"budget": "-1s"}, "non-negative"},
		{map[string]any{"budget": "30"}, "budget"},
		{map[string]any{"budget": ""}, "budget"},
		{map[string]any{"budget": 30}, "duration string"},
		{map[string]any{"budget": nil}, "duration string"},
		{"30s", "settings"},
	} {
		if _, err := newPlugin(tc.settings); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("settings %v: got %v, want error containing %q", tc.settings, err, tc.want)
		}
	}
}
