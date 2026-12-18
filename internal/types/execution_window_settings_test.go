package types

import (
	"context"
	"testing"
)

type mutableWindowSettings map[string]string

func (m mutableWindowSettings) GetString(_ context.Context, key, _ string, def string) string {
	if value, ok := m[key]; ok {
		return value
	}
	return def
}

func TestExecutionWindowProviderDefaultsToDisabledWithDefaultQueues(t *testing.T) {
	provider := NewExecutionWindowProvider(mutableWindowSettings{})
	cfg := provider.Current(context.Background())
	if cfg == nil {
		t.Fatal("Current must never return nil")
	}
	if cfg.Enabled() {
		t.Fatal("empty schedule must leave the window disabled")
	}
	if len(cfg.Queues) != len(DefaultExecutionWindowQueues) {
		t.Fatalf("default queues = %v, want %v", cfg.QueueNames(), DefaultExecutionWindowQueues)
	}
	if _, ok := cfg.Queues[QueueGraph]; !ok {
		t.Fatal("default queue list must include graph")
	}
	if _, ok := cfg.Queues[QueueDefault]; ok {
		t.Fatal("document:process queue must not be deferred by default")
	}
}

func TestExecutionWindowProviderReadsLiveSettings(t *testing.T) {
	settings := mutableWindowSettings{}
	provider := NewExecutionWindowProvider(settings)

	settings[ExecutionWindowScheduleSettingKey] = "22:00-04:00,06:00-08:00"
	settings[ExecutionWindowTimezoneSettingKey] = "Asia/Shanghai"
	settings[ExecutionWindowQueuesSettingKey] = " graph , question "

	cfg := provider.Current(context.Background())
	if !cfg.Enabled() {
		t.Fatal("valid schedule must enable the window")
	}
	if !cfg.DefersTaskType(TypeChunkExtract) || !cfg.DefersTaskType(TypeQuestionGeneration) {
		t.Fatal("configured queues must be deferred")
	}
	if cfg.DefersTaskType(TypeWikiIngest) {
		t.Fatal("unlisted queue must not be deferred")
	}
	if got := cfg.Window.Spec(); got != "22:00-04:00,06:00-08:00" {
		t.Fatalf("spec = %q", got)
	}

	// Changing the setting changes the next resolution without rebuilding the
	// provider; clearing the schedule disables the feature.
	settings[ExecutionWindowScheduleSettingKey] = ""
	disabled := provider.Current(context.Background())
	if disabled.Enabled() {
		t.Fatal("cleared schedule must disable the window immediately")
	}

	settings[ExecutionWindowScheduleSettingKey] = "not-a-window"
	invalid := provider.Current(context.Background())
	if invalid.Enabled() {
		t.Fatal("invalid schedule must degrade to disabled")
	}

	settings[ExecutionWindowScheduleSettingKey] = "22:00-04:00"
	settings[ExecutionWindowTimezoneSettingKey] = "Mars/Olympus"
	badTZ := provider.Current(context.Background())
	if badTZ.Enabled() {
		t.Fatal("invalid timezone must degrade to disabled")
	}
}

func TestExecutionWindowProviderEnvironmentFallback(t *testing.T) {
	t.Setenv(EnvExecutionWindow, "22:00-04:00")
	t.Setenv(EnvExecutionWindowTZ, "Asia/Shanghai")
	t.Setenv(EnvExecutionWindowQueues, "")

	cfg := NewExecutionWindowProvider(nil).Current(context.Background())
	if !cfg.Enabled() {
		t.Fatal("provider without settings service must still honour env vars")
	}
	for _, queue := range DefaultExecutionWindowQueues {
		if _, ok := cfg.Queues[queue]; !ok {
			t.Fatalf("default queue %q missing", queue)
		}
	}
}
