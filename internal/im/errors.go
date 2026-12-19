package im

import "errors"

// ErrChannelNotFound is returned when the requested IM channel does not exist
// in the caller's workspace.
var ErrChannelNotFound = errors.New("channel not found")
