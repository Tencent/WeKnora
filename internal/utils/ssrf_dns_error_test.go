package utils

import (
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSSRFDNSFailureRemainsRejectedAndDistinguishable(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "")
	t.Setenv("SSRF_WHITELIST_EXTRA", "")
	t.Setenv("SSRF_DNS_WHITELIST_ONLY", "false")
	ResetSSRFWhitelistForTest()
	t.Cleanup(ResetSSRFWhitelistForTest)
	for _, tc := range []struct {
		name                  string
		ips                   []net.IP
		cause                 error
		unavailable, rejected bool
	}{
		{"lookup-error", nil, errors.New("synthetic resolver failure"), true, true},
		{"no-addresses", nil, nil, true, true},
		{"restricted-address", []net.IP{net.ParseIP("127.0.0.1")}, nil, false, true},
		{"public-address", []net.IP{net.ParseIP("93.184.216.34")}, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateURLForSSRFWithLookup("https://synthetic.example/file", func(string) ([]net.IP, error) {
				return tc.ips, tc.cause
			})
			require.Equal(t, tc.rejected, errors.Is(err, ErrSSRFRequestRejected))
			require.Equal(t, tc.unavailable, errors.Is(err, ErrSSRFDNSVerificationUnavailable))
		})
	}
	for _, target := range []string{"http://localhost", "http://127.0.0.1", "file://synthetic.example/file"} {
		err := validateURLForSSRFWithLookup(target, func(string) ([]net.IP, error) {
			t.Fatal("deterministic policy refusals must not perform DNS")
			return nil, nil
		})
		require.ErrorIs(t, err, ErrSSRFRequestRejected)
		require.NotErrorIs(t, err, ErrSSRFDNSVerificationUnavailable)
	}
	err := validateURLForSSRFWithLookup("https://synthetic.example:22/file", func(string) ([]net.IP, error) {
		return nil, errors.New("synthetic DNS failure")
	})
	require.ErrorIs(t, err, ErrSSRFRequestRejected)
	require.NotErrorIs(t, err, ErrSSRFDNSVerificationUnavailable, "known restricted port remains a policy refusal")
}
