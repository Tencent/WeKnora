// Package runtime resolves one model's effective settings and assembles its
// authenticated endpoint. Provider definitions and catalog metadata are shared;
// model credentials and connection settings are resolved independently per row.
package runtime

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/models"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/types"
)

// Initialize is the application composition entry point. A failed deployment
// overlay leaves the previous catalog generation untouched.
func Initialize(configDir string) error { return Default().Initialize(configDir) }

// Initialize loads and validates deployment configuration for this instance.
func (rt *Runtime) Initialize(configDir string) error {
	return rt.loadOverlayValidated(configDir, validateDefinition)
}

// Reload replaces the deployment overlay without retaining removed overrides.
func Reload(data []byte, baseDir string) error { return Default().Reload(data, baseDir) }

// Reload validates and publishes a replacement deployment overlay for this instance.
func (rt *Runtime) Reload(data []byte, baseDir string) error {
	return rt.applyOverlayValidated(data, baseDir, validateDefinition)
}

func validateDefinition(v *Provider) error {
	switch v.Auth {
	case providers.AuthBearer, providers.AuthAPIKeyHeader, providers.AuthXAPIKey,
		providers.AuthGoogleAPIKey, providers.AuthNone, providers.AuthSigned:
	default:
		return fmt.Errorf("unknown auth style %q", v.Auth)
	}
	resolve := func(name string, kind types.ModelType) error {
		ref := Ref{Provider: v.ID, Model: name, ModelType: kind}
		if kind == types.ModelTypeDecision {
			// A provider definition has no model workspace of its own.
			ref.BaseURL = "https://workspace.example.com"
		}
		_, err := resolveWithVendor(ref, v)
		return err
	}
	for _, kind := range v.ModelTypes {
		err := resolve("custom-model", kind)
		var unsupported *UnsupportedModelError
		if err != nil && !errors.As(err, &unsupported) {
			return err
		}
	}
	for _, entry := range v.Models() {
		for protocol := range entry.AlternateCompat {
			if !protocol.Known() || protocol == api.APIOllama {
				return fmt.Errorf("model %s: unsupported alternate compat protocol %q", entry.ID, protocol)
			}
		}
		name := entry.ID
		if name == "" {
			name = strings.ReplaceAll(entry.Match, "*", "snapshot")
		}
		err := resolve(name, entry.Type)
		// Unsupported entries deliberately remain as tombstones for old rows; they
		// are hidden from pickers and must continue to produce a useful error.
		var unsupported *UnsupportedModelError
		if err != nil && (!errors.As(err, &unsupported) || (!entry.Deprecated && entry.ID != "")) {
			return err
		}
		if entry.ContextWindow < 0 || entry.MaxOutputTokens < 0 || entry.Dimension < 0 {
			return fmt.Errorf("model %s: negative model limit", name)
		}
		if _, valid := models.ParseModelType(string(entry.Type)); entry.Type != "" && !valid {
			return fmt.Errorf("model %s: unsupported type %q", name, entry.Type)
		}
	}
	return nil
}

// UnsupportedModelError records an intentional refusal for an unimplemented API.
type UnsupportedModelError struct{ Provider, Model, Reason string }

func (e *UnsupportedModelError) Error() string {
	return fmt.Sprintf(
		"catalog: %s does not serve %q through a protocol this build implements: %s",
		e.Provider,
		e.Model,
		e.Reason,
	)
}
