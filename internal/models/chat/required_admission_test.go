package chat

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type admissionProbeChat struct {
	*fakeChat
	calls int
}

func (p *admissionProbeChat) Chat(context.Context, []Message, *ChatOptions) (*types.ChatResponse, error) {
	p.calls++
	return &types.ChatResponse{}, nil
}

func (p *admissionProbeChat) ChatStream(context.Context, []Message, *ChatOptions) (<-chan types.StreamResponse, error) {
	p.calls++
	ch := make(chan types.StreamResponse)
	close(ch)
	return ch, nil
}

func TestChatRequiredAdmissionStopsBothProviderEntrypoints(t *testing.T) {
	limiter.SetGovernor(limiter.NewRedisLimiter(nil), 1)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })
	provider := &admissionProbeChat{fakeChat: &fakeChat{id: "required-chat"}}
	w := &concurrencyChat{inner: provider}
	ctx := limiter.WithRequiredAdmission(t.Context())
	_, err := w.Chat(ctx, nil, nil)
	require.ErrorIs(t, err, limiter.ErrAdmissionUnavailable)
	stream, err := w.ChatStream(ctx, nil, nil)
	require.ErrorIs(t, err, limiter.ErrAdmissionUnavailable)
	require.Nil(t, stream)
	require.Zero(t, provider.calls)
	_, err = w.Chat(t.Context(), nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, provider.calls, "interactive policy remains unchanged")
}
