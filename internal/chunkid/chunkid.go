// Package chunkid generates chunk IDs that encode the workspace owning the
// row. A workspace may bind a dedicated store only while it is empty, and the
// binding is irreversible, so the ID alone routes an ID-only lookup to one
// store without a lookup table: a legacy UUID always belongs to the primary
// database and a prefixed ID always belongs to the store bound to its
// workspace at creation time.
//
// Layout (36 lowercase hex chars, matching the varchar(36) id column):
//
//	[10 hex: tenantID, 40 bits][26 hex: random, 104 bits]
//
// 104 random bits keep the collision probability negligible at 10^10 rows,
// and distinct workspace prefixes make cross-workspace collisions impossible.
// Legacy UUIDs are 36 chars with four hyphens, so they never match the strict
// hex format. See docs/design/workspace-database-isolation.md.
package chunkid

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
)

const (
	// tenantHexDigits is the fixed-width hex encoding of the workspace prefix.
	tenantHexDigits = 10
	// randomBytes supplies the 26 hex random chars.
	randomBytes = 13
	// IDLength is the length of a routed ID.
	IDLength = tenantHexDigits + randomBytes*2
	// maxTenantID is the largest workspace ID representable in tenantHexDigits.
	maxTenantID = uint64(1)<<(tenantHexDigits*4) - 1
)

// MaxTenantID reports the largest workspace ID that can be encoded. The
// binding handler rejects workspaces beyond this range before any row exists.
func MaxTenantID() uint64 { return maxTenantID }

// New returns a chunk ID for tenantID. Workspaces beyond the encodable range
// fall back to prefix 0 (the primary database); Bind never lets such a
// workspace acquire a dedicated store, so the fallback is always correct.
func New(tenantID uint64) string {
	if tenantID > maxTenantID {
		tenantID = 0
	}
	buf := make([]byte, IDLength)
	for i := 0; i < tenantHexDigits; i++ {
		buf[i] = '0'
	}
	prefix := strconv.FormatUint(tenantID, 16)
	copy(buf[tenantHexDigits-len(prefix):tenantHexDigits], prefix)
	random := make([]byte, randomBytes)
	if _, err := rand.Read(random); err != nil {
		// crypto/rand failures are not recoverable here; fail loudly rather
		// than silently reusing an ID.
		panic("chunkid: crypto/rand failed: " + err.Error())
	}
	hex.Encode(buf[tenantHexDigits:], random)
	return string(buf)
}

// TenantID reports the workspace encoded in id. ok is false for legacy UUIDs
// and any other non-routed format, meaning the row belongs to the primary
// database.
func TenantID(id string) (uint64, bool) {
	if len(id) != IDLength {
		return 0, false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return 0, false
		}
	}
	tenantID, err := strconv.ParseUint(id[:tenantHexDigits], 16, 64)
	if err != nil {
		return 0, false
	}
	return tenantID, true
}
