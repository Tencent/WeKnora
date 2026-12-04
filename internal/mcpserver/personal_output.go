package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Error and panic values are opaque: neither is an authorized document result.
func personalToolBoundary(next server.ToolHandlerFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
		defer func() {
			if recover() != nil {
				panicFailure := perftrace.WithFailure(
					perftrace.FailureToolExecution, perftrace.CausePanic, errors.New("tool panic"),
				)
				perftrace.RecordFailure(ctx, perftrace.FailureToolExecution,
					panicFailure)
				result, err = mcp.NewToolResultError(safePersonalFailureText(ctx)), nil
			}
		}()
		result, err = next(ctx, req)
		if err != nil || result == nil || result.IsError {
			if err != nil {
				perftrace.RecordFailure(ctx, perftrace.FailureToolExecution, err)
			}
			return mcp.NewToolResultError(safePersonalFailureText(ctx)), nil
		}
		return result, nil
	}
}

type personalTechnicalRoutesKey struct{}

func redactPersonalOutput(raw []byte) ([]byte, error) {
	return redactPersonalOutputWithRoutes(raw, false)
}

func redactPersonalOutputWithRoutes(raw []byte, technicalRoutes bool) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber() // preserve uint64 identities exactly, including values > 2^53
	var value any
	if err := d.Decode(&value); err != nil {
		return nil, err
	}
	var walk func(any) (any, error)
	walk = func(value any) (any, error) {
		switch v := value.(type) {
		case string:
			if technicalRoutes {
				return access.SanitizePortalTechnicalOutputText(v)
			}
			return access.SanitizePortalOutputText(v)
		case []any:
			for i := range v {
				next, err := walk(v[i])
				if err != nil {
					return nil, err
				}
				v[i] = next
			}
		case map[string]any:
			for key, old := range v {
				next, err := walk(old)
				if err != nil {
					return nil, err
				}
				v[key] = next
			}
		}
		return value, nil
	}
	value, err := walk(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
