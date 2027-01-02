package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/config"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
	"github.com/Tencent/WeKnora/cli/internal/prompt"
	"github.com/Tencent/WeKnora/cli/internal/secrets"
)

// newLogoutFactory builds a Factory whose Config closure mutates the supplied
// cfg in place - runLogout writes back via config.Save which touches disk, so
// tests use t.Setenv("XDG_CONFIG_HOME", t.TempDir()) at the call site to
// isolate the on-disk file.
func newLogoutFactory(t *testing.T, cfg *config.Config, store secrets.Store) *cmdutil.Factory {
	t.Helper()
	return &cmdutil.Factory{
		Config:   func() (*config.Config, error) { return cfg, nil },
		Secrets:  func() (secrets.Store, error) { return store, nil },
		Prompter: func() prompt.Prompter { return &prompt.AgentPrompter{} },
	}
}

func isolateConfig(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

func TestLogout_CurrentProfile(t *testing.T) {
	isolateConfig(t)
	_, _ = iostreams.SetForTest(t)
	store := secrets.NewMemStore()
	require.NoError(t, store.Set("prod", "access", "jwt-prod"))
	require.NoError(t, store.Set("prod", "refresh", "rfr-prod"))
	require.NoError(t, store.Set("staging", "api_key", "sk-staging"))

	cfg := &config.Config{
		CurrentProfile: "prod",
		Profiles: map[string]config.Profile{
			"prod":    {Host: "https://prod", TokenRef: store.Ref("prod", "access"), RefreshRef: store.Ref("prod", "refresh")},
			"staging": {Host: "https://staging", APIKeyRef: store.Ref("staging", "api_key")},
		},
	}
	require.NoError(t, runLogout(&LogoutOptions{Yes: true}, &cmdutil.FormatOptions{Mode: cmdutil.FormatText}, newLogoutFactory(t, cfg, store)))

	assert.Equal(t, "prod", cfg.CurrentProfile, "active profile stays selected — logout clears creds, not the profile")
	require.Contains(t, cfg.Profiles, "prod", "profile stays registered after logout")
	assert.Empty(t, cfg.Profiles["prod"].APIKeyRef, "credential ref cleared")
	assert.Empty(t, cfg.Profiles["prod"].TokenRef, "credential ref cleared")
	assert.Empty(t, cfg.Profiles["prod"].RefreshRef, "credential ref cleared")
	assert.Equal(t, "https://prod", cfg.Profiles["prod"].Host, "host preserved for re-login")
	assert.Contains(t, cfg.Profiles, "staging", "non-target profile untouched")

	// Secrets gone for the removed profile, kept for the survivor.
	if _, err := store.Get("prod", "access"); err == nil {
		t.Error("prod access secret should be deleted")
	}
	if v, _ := store.Get("staging", "api_key"); v != "sk-staging" {
		t.Errorf("staging secret unexpectedly cleared: %q", v)
	}
}

// TestLogout_ActiveProfileViaOverride exercises targeting a non-default
// profile. Production resolves this via the global --profile flag (which
// rewrites cfg.CurrentProfile in Factory.Config); here we simulate that by
// setting CurrentProfile=staging directly, since runLogout's single target is
// the active profile.
func TestLogout_ActiveProfileViaOverride(t *testing.T) {
	isolateConfig(t)
	_, _ = iostreams.SetForTest(t)
	store := secrets.NewMemStore()
	require.NoError(t, store.Set("staging", "api_key", "sk-staging"))

	cfg := &config.Config{
		CurrentProfile: "staging", // global --profile staging resolves to this
		Profiles: map[string]config.Profile{
			"prod":    {Host: "https://prod", TokenRef: "tok"},
			"staging": {Host: "https://staging", APIKeyRef: store.Ref("staging", "api_key")},
		},
	}
	require.NoError(t, runLogout(&LogoutOptions{Yes: true}, &cmdutil.FormatOptions{Mode: cmdutil.FormatText}, newLogoutFactory(t, cfg, store)))

	require.Contains(t, cfg.Profiles, "staging", "target profile stays registered (creds cleared, not removed)")
	assert.Empty(t, cfg.Profiles["staging"].APIKeyRef, "target's credential ref cleared")
	assert.Contains(t, cfg.Profiles, "prod", "non-target profile untouched")
}

func TestLogout_All(t *testing.T) {
	isolateConfig(t)
	_, _ = iostreams.SetForTest(t)
	store := secrets.NewMemStore()
	cfg := &config.Config{
		CurrentProfile: "prod",
		Profiles: map[string]config.Profile{
			"prod":    {Host: "https://prod"},
			"staging": {Host: "https://staging"},
		},
	}
	require.NoError(t, runLogout(&LogoutOptions{All: true, Yes: true}, &cmdutil.FormatOptions{Mode: cmdutil.FormatText}, newLogoutFactory(t, cfg, store)))

	// --all clears every profile's credentials but keeps the profiles registered.
	require.NotEmpty(t, cfg.Profiles, "profiles stay registered after logout --all")
	for name, p := range cfg.Profiles {
		assert.Empty(t, p.APIKeyRef, "%s api-key ref cleared", name)
		assert.Empty(t, p.TokenRef, "%s token ref cleared", name)
		assert.Empty(t, p.RefreshRef, "%s refresh ref cleared", name)
	}
	assert.Equal(t, "prod", cfg.CurrentProfile, "active selection is preserved; logout clears creds, not the profile")
}

func TestLogout_NoProfiles(t *testing.T) {
	isolateConfig(t)
	_, _ = iostreams.SetForTest(t)
	cfg := &config.Config{}
	err := runLogout(&LogoutOptions{}, &cmdutil.FormatOptions{Mode: cmdutil.FormatText}, newLogoutFactory(t, cfg, secrets.NewMemStore()))
	require.Error(t, err)
	var typed *cmdutil.Error
	require.ErrorAs(t, err, &typed)
	assert.Equal(t, cmdutil.CodeAuthUnauthenticated, typed.Code)
}

// TestLogout_ActiveProfileMissing covers the corrupt-config case where the
// active profile name (e.g. set via --profile ghost) has no matching entry.
func TestLogout_ActiveProfileMissing(t *testing.T) {
	isolateConfig(t)
	_, _ = iostreams.SetForTest(t)
	cfg := &config.Config{
		CurrentProfile: "ghost", // points at a non-existent entry
		Profiles:       map[string]config.Profile{"prod": {Host: "https://prod"}},
	}
	err := runLogout(&LogoutOptions{}, &cmdutil.FormatOptions{Mode: cmdutil.FormatText}, newLogoutFactory(t, cfg, secrets.NewMemStore()))
	require.Error(t, err)
	var typed *cmdutil.Error
	require.ErrorAs(t, err, &typed)
	assert.Equal(t, cmdutil.CodeLocalProfileNotFound, typed.Code)
}

func TestLogout_NoCurrentNoFlag(t *testing.T) {
	isolateConfig(t)
	_, _ = iostreams.SetForTest(t)
	cfg := &config.Config{
		Profiles: map[string]config.Profile{"prod": {Host: "https://prod"}},
	}
	err := runLogout(&LogoutOptions{}, &cmdutil.FormatOptions{Mode: cmdutil.FormatText}, newLogoutFactory(t, cfg, secrets.NewMemStore()))
	require.Error(t, err)
	var typed *cmdutil.Error
	require.ErrorAs(t, err, &typed)
	assert.Equal(t, cmdutil.CodeInputMissingFlag, typed.Code)
}

// TestLogout_NoNameFlag asserts the --name flag is gone (logout now targets
// the active profile / global --profile) while --all stands alone.
func TestLogout_NoNameFlag(t *testing.T) {
	isolateConfig(t)
	_, _ = iostreams.SetForTest(t)
	cfg := &config.Config{Profiles: map[string]config.Profile{"a": {}}}
	cmd := NewCmdLogout(newLogoutFactory(t, cfg, secrets.NewMemStore()))
	assert.Nil(t, cmd.Flags().Lookup("name"), "--name flag must be removed")
	assert.NotNil(t, cmd.Flags().Lookup("all"), "--all flag must remain")
}

// TestLogout_ProfileOverridePreservesPersistedCurrentProfile guards the
// one-shot contract of --profile / WEKNORA_PROFILE: logging out an overridden
// profile (or --all while an override is active) must leave current_profile on
// disk pointing at the user's original default profile.
func TestLogout_ProfileOverridePreservesPersistedCurrentProfile(t *testing.T) {
	t.Run("single profile", func(t *testing.T) {
		isolateConfig(t)
		_, _ = iostreams.SetForTest(t)
		t.Setenv("WEKNORA_PROFILE", "")

		store := secrets.NewMemStore()
		require.NoError(t, store.Set("prod", "access", "jwt-prod"))
		require.NoError(t, store.Set("staging", "api_key", "sk-staging"))
		require.NoError(t, config.Save(&config.Config{
			CurrentProfile: "prod",
			Profiles: map[string]config.Profile{
				"prod":    {Host: "https://prod.example.com", TokenRef: store.Ref("prod", "access")},
				"staging": {Host: "https://staging.example.com", APIKeyRef: store.Ref("staging", "api_key")},
			},
		}))

		f := cmdutil.New()
		f.ProfileOverride = "staging"
		f.Secrets = func() (secrets.Store, error) { return store, nil }
		f.Prompter = func() prompt.Prompter { return prompt.AgentPrompter{} }

		require.NoError(t, runLogout(&LogoutOptions{Yes: true}, &cmdutil.FormatOptions{Mode: cmdutil.FormatText}, f))

		diskCfg, err := config.Load()
		require.NoError(t, err)
		assert.Equal(t, "prod", diskCfg.CurrentProfile, "--profile override must not overwrite current_profile on disk")
		require.Contains(t, diskCfg.Profiles, "staging", "staging profile must stay registered after logout")
		assert.Equal(t, "https://staging.example.com", diskCfg.Profiles["staging"].Host, "staging host must be preserved")
		assert.Empty(t, diskCfg.Profiles["staging"].APIKeyRef, "staging credential ref should be cleared")
		require.Contains(t, diskCfg.Profiles, "prod", "prod profile must stay registered")
		assert.Equal(t, "https://prod.example.com", diskCfg.Profiles["prod"].Host, "prod host must be preserved")
		assert.Equal(t, store.Ref("prod", "access"), diskCfg.Profiles["prod"].TokenRef, "prod profile must stay untouched")

		_, err = store.Get("staging", "api_key")
		assert.Error(t, err, "staging secret should be deleted")
		gotProd, err := store.Get("prod", "access")
		require.NoError(t, err)
		assert.Equal(t, "jwt-prod", gotProd)
	})

	t.Run("all profiles", func(t *testing.T) {
		isolateConfig(t)
		_, _ = iostreams.SetForTest(t)
		t.Setenv("WEKNORA_PROFILE", "")

		store := secrets.NewMemStore()
		require.NoError(t, store.Set("prod", "access", "jwt-prod"))
		require.NoError(t, store.Set("staging", "api_key", "sk-staging"))
		require.NoError(t, config.Save(&config.Config{
			CurrentProfile: "prod",
			Profiles: map[string]config.Profile{
				"prod":    {Host: "https://prod.example.com", TokenRef: store.Ref("prod", "access")},
				"staging": {Host: "https://staging.example.com", APIKeyRef: store.Ref("staging", "api_key")},
			},
		}))

		f := cmdutil.New()
		f.ProfileOverride = "staging"
		f.Secrets = func() (secrets.Store, error) { return store, nil }
		f.Prompter = func() prompt.Prompter { return prompt.AgentPrompter{} }

		require.NoError(t, runLogout(&LogoutOptions{All: true, Yes: true}, &cmdutil.FormatOptions{Mode: cmdutil.FormatText}, f))

		diskCfg, err := config.Load()
		require.NoError(t, err)
		assert.Equal(t, "prod", diskCfg.CurrentProfile, "--profile override must not overwrite current_profile on --all logout")
		require.Contains(t, diskCfg.Profiles, "prod", "prod profile must stay registered")
		assert.Equal(t, "https://prod.example.com", diskCfg.Profiles["prod"].Host)
		assert.Empty(t, diskCfg.Profiles["prod"].TokenRef)
		require.Contains(t, diskCfg.Profiles, "staging", "staging profile must stay registered")
		assert.Equal(t, "https://staging.example.com", diskCfg.Profiles["staging"].Host)
		assert.Empty(t, diskCfg.Profiles["staging"].APIKeyRef)
	})
}

// TestLogout_ProfileOverrideIncludedInRetryArgv verifies that exit-10
// confirmation envelopes preserve the --profile override so approving
// retry_argv logs out the intended profile rather than the persisted default.
func TestLogout_ProfileOverrideIncludedInRetryArgv(t *testing.T) {
	seed := func(t *testing.T) *cmdutil.Factory {
		t.Helper()
		isolateConfig(t)
		_, _ = iostreams.SetForTest(t)
		t.Setenv("WEKNORA_PROFILE", "")
		require.NoError(t, config.Save(&config.Config{
			CurrentProfile: "prod",
			Profiles: map[string]config.Profile{
				"prod":    {Host: "https://prod.example.com", TokenRef: "mem://prod/access"},
				"staging": {Host: "https://staging.example.com", APIKeyRef: "mem://staging/api_key"},
			},
		}))
		f := cmdutil.New()
		f.Secrets = func() (secrets.Store, error) { return secrets.NewMemStore(), nil }
		f.Prompter = func() prompt.Prompter { return prompt.AgentPrompter{} }
		return f
	}

	t.Run("single profile override carries --profile", func(t *testing.T) {
		f := seed(t)
		f.ProfileOverride = "staging"
		err := runLogout(&LogoutOptions{}, &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON}, f)
		require.Error(t, err)
		var typed *cmdutil.Error
		require.ErrorAs(t, err, &typed)
		assert.Equal(t, cmdutil.CodeInputConfirmationRequired, typed.Code)
		assert.Equal(t, []string{"weknora", "--profile", "staging", "auth", "logout", "-y"}, typed.RetryArgv)
	})

	t.Run("no override keeps default retry_argv", func(t *testing.T) {
		f := seed(t)
		err := runLogout(&LogoutOptions{}, &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON}, f)
		require.Error(t, err)
		var typed *cmdutil.Error
		require.ErrorAs(t, err, &typed)
		assert.Equal(t, cmdutil.CodeInputConfirmationRequired, typed.Code)
		assert.Equal(t, []string{"weknora", "auth", "logout", "-y"}, typed.RetryArgv)
	})

	t.Run("all ignores override in retry_argv", func(t *testing.T) {
		f := seed(t)
		f.ProfileOverride = "staging"
		err := runLogout(&LogoutOptions{All: true}, &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON}, f)
		require.Error(t, err)
		var typed *cmdutil.Error
		require.ErrorAs(t, err, &typed)
		assert.Equal(t, cmdutil.CodeInputConfirmationRequired, typed.Code)
		assert.Equal(t, []string{"weknora", "auth", "logout", "--all", "-y"}, typed.RetryArgv)
	})

	t.Run("invalid override profile name rejected before retry_argv", func(t *testing.T) {
		isolateConfig(t)
		_, _ = iostreams.SetForTest(t)
		t.Setenv("WEKNORA_PROFILE", "")
		require.NoError(t, config.Save(&config.Config{
			CurrentProfile: "prod",
			Profiles: map[string]config.Profile{
				"prod":     {Host: "https://prod.example.com"},
				"bad;name": {Host: "https://staging.example.com", APIKeyRef: "mem://bad/api_key"},
			},
		}))
		f := cmdutil.New()
		f.ProfileOverride = "bad;name"
		f.Secrets = func() (secrets.Store, error) { return secrets.NewMemStore(), nil }
		f.Prompter = func() prompt.Prompter { return prompt.AgentPrompter{} }

		err := runLogout(&LogoutOptions{}, &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON}, f)
		require.Error(t, err)
		var typed *cmdutil.Error
		require.ErrorAs(t, err, &typed)
		assert.Equal(t, cmdutil.CodeInputInvalidArgument, typed.Code)
		assert.Empty(t, typed.RetryArgv)

		// --dry-run must reject the same invalid override identically.
		cmd := NewCmdLogout(f)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs([]string{"--dry-run"})
		dryErr := cmd.Execute()
		require.Error(t, dryErr)
		var dryTyped *cmdutil.Error
		require.ErrorAs(t, dryErr, &dryTyped)
		assert.Equal(t, cmdutil.CodeInputInvalidArgument, dryTyped.Code)
	})
}
