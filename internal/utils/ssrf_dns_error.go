package utils

import "errors"

// ErrSSRFDNSVerificationUnavailable means no verified DNS result was obtained.
// The request remains rejected; this marker never authorizes a connection.
var ErrSSRFDNSVerificationUnavailable = errors.New("outbound DNS verification unavailable")
