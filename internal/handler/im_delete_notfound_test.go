package handler

import (
	"errors"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/stretchr/testify/require"
)

func TestIMChannelDeleteErrorMapping(t *testing.T) {
	notFound := imChannelDeleteAppError(im.ErrChannelNotFound)
	require.Equal(t, http.StatusNotFound, notFound.HTTPCode)
	require.Equal(t, "channel not found", notFound.Message)

	internal := imChannelDeleteAppError(errors.New("dial tcp 10.0.0.1:443: connection refused"))
	require.Equal(t, http.StatusInternalServerError, internal.HTTPCode)
	require.NotContains(t, internal.Error(), "10.0.0.1")
	require.NotContains(t, internal.Error(), "connection refused")
}
