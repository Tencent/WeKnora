package vlm

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestConfigFromModel_RemoteDefaultsToOpenAI(t *testing.T) {
	m := &types.Model{
		ID:     "v1",
		Name:   "gpt-4o",
		Source: types.ModelSourceRemote,
		Parameters: types.ModelParameters{
			BaseURL:       "https://api.example.com/v1",
			APIKey:        "sk",
			Provider:      "openai",
			ExtraConfig:   map[string]string{"x": "y"},
			CustomHeaders: map[string]string{"H": "v"},
		},
	}
	cfg := ConfigFromModel(m, "app", "secret")
	if cfg.InterfaceType != "openai" {
		t.Errorf("expected openai default for remote, got %q", cfg.InterfaceType)
	}
	if cfg.CustomHeaders["H"] != "v" {
		t.Errorf("CustomHeaders not propagated: %+v", cfg.CustomHeaders)
	}
	if cfg.Extra["x"] != "y" {
		t.Errorf("ExtraConfig not propagated as Extra: %+v", cfg.Extra)
	}
	if cfg.AppID != "app" || cfg.AppSecret != "secret" {
		t.Errorf("cloud creds mismatch: %+v", cfg)
	}
}

func TestConfigFromModel_LocalDefaultsToOllama(t *testing.T) {
	m := &types.Model{
		Name:   "qwen2-vl",
		Source: types.ModelSourceLocal,
	}
	cfg := ConfigFromModel(m, "", "")
	if cfg.InterfaceType != "ollama" {
		t.Errorf("expected ollama default for local, got %q", cfg.InterfaceType)
	}
}

func TestConfigFromModel_RespectsExplicitInterface(t *testing.T) {
	m := &types.Model{
		Name:   "qwen2-vl",
		Source: types.ModelSourceRemote,
		Parameters: types.ModelParameters{
			InterfaceType: "ollama",
		},
	}
	if got := ConfigFromModel(m, "", "").InterfaceType; got != "ollama" {
		t.Errorf("expected explicit interface to win, got %q", got)
	}
}

func TestConfigFromModel_UsesPersistedVLMRequestBudget(t *testing.T) {
	params := types.ModelParameters{
		ExtraConfig: map[string]string{"vlm_requests_per_minute": " 60 ", "temperature": "0.2"},
	}
	stored, err := params.Value()
	if err != nil {
		t.Fatal(err)
	}
	var row types.Model
	if err := row.Parameters.Scan(stored); err != nil {
		t.Fatal(err)
	}
	cfg := ConfigFromModel(&row, "", "")
	if cfg.RequestsPerMinute != 60 {
		t.Errorf("RequestsPerMinute = %d, want 60", cfg.RequestsPerMinute)
	}
	if _, exists := cfg.Extra["vlm_requests_per_minute"]; exists {
		t.Error("client-side request budget passed to provider configuration")
	}
	if cfg.Extra["temperature"] != "0.2" || row.Parameters.ExtraConfig["vlm_requests_per_minute"] != " 60 " {
		t.Error("mapping the request budget changed unrelated settings or the model row")
	}
}
