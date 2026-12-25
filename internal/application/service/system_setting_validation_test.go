package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

func TestValidateWorkerConcurrencyMinimums(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		value   any
		wantErr bool
	}{
		{name: "core zero", key: "asynq.core_concurrency", value: 0, wantErr: true},
		{name: "core minimum", key: "asynq.core_concurrency", value: 1},
		{name: "postprocess minimum", key: "asynq.postprocess_concurrency", value: 1},
		{name: "enrichment minimum", key: "asynq.enrichment_concurrency", value: 1},
		{name: "maintenance minimum", key: "asynq.maintenance_concurrency", value: 1},
		{name: "shared minimum", key: "asynq.shared_concurrency", value: 1},
		{name: "wiki zero", key: "asynq.wiki_concurrency", value: 0, wantErr: true},
		{name: "wiki minimum", key: "asynq.wiki_concurrency", value: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRegistryEntry(tt.key, tt.value)
			if tt.wantErr && err == nil {
				t.Fatal("expected validation error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

type registrationSettingRepo struct {
	interfaces.SystemSettingRepository
	row *types.SystemSetting
}

func (r *registrationSettingRepo) Get(context.Context, string) (*types.SystemSetting, error) {
	return r.row, nil
}

func (r *registrationSettingRepo) Upsert(_ context.Context, row *types.SystemSetting) error {
	r.row = row
	return nil
}

func TestValidateRegistrationModes(t *testing.T) {
	svc := &systemSettingService{repo: &registrationSettingRepo{}, cache: make(map[string]*types.SystemSetting)}
	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "system-admin")
	for _, mode := range []string{"self_serve", "invite_register", "invite_only"} {
		row, err := svc.Update(ctx, "auth.registration_mode", mode)
		if err != nil {
			t.Fatalf("mode %q rejected: %v", mode, err)
		}
		if len(row.Enum) != 3 || svc.GetString(ctx, "auth.registration_mode", "", "") != mode {
			t.Fatalf("saved mode %q must be effective and expose all three choices", mode)
		}
	}
	if _, err := svc.Update(ctx, "auth.registration_mode", "unknown"); err == nil {
		t.Fatal("unknown registration mode accepted")
	}
}

func TestValidateExecutionWindowSettings(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		value   any
		wantErr bool
	}{
		{name: "schedule empty disables", key: types.ExecutionWindowScheduleSettingKey, value: ""},
		{name: "schedule single range", key: types.ExecutionWindowScheduleSettingKey, value: "22:00-04:00"},
		{
			name: "schedule multiple ranges", key: types.ExecutionWindowScheduleSettingKey,
			value: "22:00-04:00,06:00-08:00",
		},
		{name: "schedule malformed", key: types.ExecutionWindowScheduleSettingKey, value: "22:00", wantErr: true},
		{name: "schedule bad clock", key: types.ExecutionWindowScheduleSettingKey, value: "25:00-04:00", wantErr: true},
		{name: "timezone empty", key: types.ExecutionWindowTimezoneSettingKey, value: ""},
		{name: "timezone valid", key: types.ExecutionWindowTimezoneSettingKey, value: "Asia/Shanghai"},
		{name: "timezone invalid", key: types.ExecutionWindowTimezoneSettingKey, value: "Mars/Olympus", wantErr: true},
		{name: "queues empty uses defaults", key: types.ExecutionWindowQueuesSettingKey, value: ""},
		{name: "queues valid", key: types.ExecutionWindowQueuesSettingKey, value: "summary, graph"},
		{name: "queues unknown", key: types.ExecutionWindowQueuesSettingKey, value: "summary,typo", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRegistryEntry(tt.key, tt.value)
			if tt.wantErr && err == nil {
				t.Fatal("expected validation error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

func TestExecutionWindowSettingsRegistered(t *testing.T) {
	for _, key := range []string{
		types.ExecutionWindowScheduleSettingKey,
		types.ExecutionWindowTimezoneSettingKey,
		types.ExecutionWindowQueuesSettingKey,
	} {
		spec, ok := registry[key]
		if !ok {
			t.Fatalf("setting %q is not registered", key)
		}
		if spec.Type != "string" || spec.Category != "worker" || spec.RequiresRestart {
			t.Fatalf("setting %q spec = %+v", key, spec)
		}
	}
}
