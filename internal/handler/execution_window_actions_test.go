package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
)

type fixedExecutionWindowSettings struct {
	values map[string]string
}

func (s fixedExecutionWindowSettings) GetString(_ context.Context, key, _ string, def string) string {
	if value, ok := s.values[key]; ok {
		return value
	}
	return def
}

type rescheduleTestSettings struct {
	runtimeTestSettings
	values      map[string]string
	resetKey    string
	resetErr    error
	updateCount int
}

func (s *rescheduleTestSettings) GetString(_ context.Context, key, _ string, def string) string {
	if value, ok := s.values[key]; ok {
		return value
	}
	return def
}

func (s *rescheduleTestSettings) Update(_ context.Context, key string, raw any) (*types.SystemSetting, error) {
	s.updateCount++
	if value, ok := raw.(string); ok {
		if s.values == nil {
			s.values = map[string]string{}
		}
		s.values[key] = value
	}
	return &types.SystemSetting{Key: key}, nil
}

func (s *rescheduleTestSettings) Reset(_ context.Context, key string) error {
	s.resetKey = key
	if s.resetErr != nil {
		return s.resetErr
	}
	delete(s.values, key)
	return nil
}

type recordingScheduledTaskRescheduler struct {
	runtimeTestInspector
	queues []string
	moved  int64
	calls  int
}

func (r *recordingScheduledTaskRescheduler) RunAllScheduledTasks(_ context.Context, queues []string) (int64, error) {
	r.calls++
	r.queues = append([]string(nil), queues...)
	return r.moved, nil
}

type progressEnqueuerStub struct {
	provider *types.ExecutionWindowProvider
}

func (progressEnqueuerStub) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{Type: task.Type()}, nil
}

func (s progressEnqueuerStub) DefersTaskTypeAt(ctx context.Context, taskType string, at time.Time) bool {
	cfg := s.provider.Current(ctx)
	return cfg.DefersTaskType(taskType) && !cfg.Window.IsOpenAt(at)
}

func shanghaiTime(t *testing.T, day, hour int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	return time.Date(2026, 12, day, hour, 0, 0, 0, loc)
}

func closedWindowSettingsNow(t *testing.T) (fixedExecutionWindowSettings, time.Time) {
	t.Helper()
	now := time.Now().UTC()
	start := (now.Hour() + 2) % 24
	end := (start + 1) % 24
	settings := fixedExecutionWindowSettings{values: map[string]string{
		types.ExecutionWindowScheduleSettingKey: fmt.Sprintf("%02d:00-%02d:00", start, end),
		types.ExecutionWindowTimezoneSettingKey: "UTC",
	}}
	cfg := types.NewExecutionWindowProvider(settings).Current(context.Background())
	if cfg.Window.IsOpenAt(now) {
		t.Fatalf("test window %q must be closed at %s", cfg.Window.Spec(), now.Format(time.RFC3339))
	}
	return settings, cfg.Window.NextOpen(now)
}

func TestRuntimeTaskRunNowRefusesWhileExecutionWindowClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := shanghaiTime(t, 18, 10)
	settings := fixedExecutionWindowSettings{values: map[string]string{
		types.ExecutionWindowScheduleSettingKey: "22:00-04:00",
		types.ExecutionWindowTimezoneSettingKey: "Asia/Shanghai",
	}}
	inspector := &runtimeTaskTestInspector{tasks: []types.RuntimeTaskInfo{{
		ID: "task-1", Queue: types.QueueGraph, Type: types.TypeChunkExtract,
		State:          types.RuntimeTaskScheduled,
		AllowedActions: []types.RuntimeTaskAction{types.RuntimeTaskActionRunNow},
	}}}
	handler := &SystemHandler{
		taskInspector:   inspector,
		executionWindow: types.NewExecutionWindowProvider(settings),
		now:             func() time.Time { return now },
	}

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{
		{Key: "queue", Value: types.QueueGraph},
		{Key: "task_id", Value: "task-1"},
		{Key: "action", Value: string(types.RuntimeTaskActionRunNow)},
	}
	ctx.Request = httptest.NewRequest(http.MethodPost, "/run-now", nil)
	handler.MutateRuntimeTask(ctx)

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	if inspector.retriedTask != "" {
		t.Fatalf("closed window must not move task to pending: %q", inspector.retriedTask)
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["code"] != "execution_window_closed" {
		t.Fatalf("code = %v, want execution_window_closed", response["code"])
	}
	message, _ := response["error"].(string)
	if !strings.Contains(message, "2026-12-18T22:00:00+08:00") {
		t.Fatalf("error message must name the next opening, got %q", message)
	}

	// Inside the window the same admin action runs normally.
	now = shanghaiTime(t, 18, 23)
	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{
		{Key: "queue", Value: types.QueueGraph},
		{Key: "task_id", Value: "task-1"},
		{Key: "action", Value: string(types.RuntimeTaskActionRunNow)},
	}
	ctx.Request = httptest.NewRequest(http.MethodPost, "/run-now", nil)
	handler.MutateRuntimeTask(ctx)
	if recorder.Code != http.StatusOK || inspector.retriedTask != "task-1" {
		t.Fatalf("open window run now failed: status=%d inspector=%+v", recorder.Code, inspector)
	}
}

func TestUpdateExecutionWindowSettingReschedulesParkedTasks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings := &rescheduleTestSettings{values: map[string]string{
		types.ExecutionWindowScheduleSettingKey: "22:00-04:00",
		types.ExecutionWindowTimezoneSettingKey: "Asia/Shanghai",
		types.ExecutionWindowQueuesSettingKey:   "wiki,graph",
	}}
	rescheduler := &recordingScheduledTaskRescheduler{moved: 4}
	handler := &SystemHandler{
		systemSettingSvc: settings,
		executionWindow:  types.NewExecutionWindowProvider(settings),
		taskInspector:    rescheduler,
	}

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "key", Value: types.ExecutionWindowScheduleSettingKey}}
	ctx.Request = httptest.NewRequest(http.MethodPut, "/settings/execution_window.schedule",
		strings.NewReader(`{"value":"12:00-14:00"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler.UpdateSystemSetting(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if rescheduler.calls != 1 {
		t.Fatalf("reschedule calls = %d, want 1", rescheduler.calls)
	}
	if got, want := strings.Join(rescheduler.queues, ","), "graph,wiki"; got != want {
		t.Fatalf("rescheduled queues = %q, want %q", got, want)
	}

	// Saving the same value again is a no-op and must not wake parked tasks.
	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "key", Value: types.ExecutionWindowScheduleSettingKey}}
	ctx.Request = httptest.NewRequest(http.MethodPut, "/settings/execution_window.schedule",
		strings.NewReader(`{"value":"12:00-14:00"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler.UpdateSystemSetting(ctx)
	if recorder.Code != http.StatusOK || rescheduler.calls != 1 {
		t.Fatalf("same-value save must not reschedule: status=%d calls=%d", recorder.Code, rescheduler.calls)
	}

	// Resetting the setting removes the override and wakes the queues that
	// were deferred under the old window.
	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "key", Value: types.ExecutionWindowScheduleSettingKey}}
	ctx.Request = httptest.NewRequest(http.MethodDelete, "/settings/execution_window.schedule", nil)
	handler.ResetSystemSetting(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("reset status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if settings.resetKey != types.ExecutionWindowScheduleSettingKey || rescheduler.calls != 2 {
		t.Fatalf("reset did not reschedule: key=%q calls=%d", settings.resetKey, rescheduler.calls)
	}
}

func TestStartDocumentWikiRefusesWhileExecutionWindowClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings, nextOpen := closedWindowSettingsNow(t)
	provider := types.NewExecutionWindowProvider(settings)
	progress := service.NewDocumentProgressService(
		nil, progressEnqueuerStub{provider: provider}, provider, nil,
	)
	handler := &SystemHandler{documentProgress: progress}

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/wiki-start", strings.NewReader(`{"count":1}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler.StartDocumentWiki(ctx)

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["code"] != "execution_window_closed" {
		t.Fatalf("code = %v, want execution_window_closed", response["code"])
	}
	message, _ := response["error"].(string)
	if !strings.Contains(message, nextOpen.Format(time.RFC3339)) {
		t.Fatalf("error message must name the next opening %s, got %q",
			nextOpen.Format(time.RFC3339), message)
	}
}
