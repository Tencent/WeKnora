package docparser

import "testing"

// The self-hosted MinerU API rejects legacy binary Office formats (they are
// absent from SUPPORTED_UPLOAD_SUFFIXES in MinerU's fast_api.py). Claiming
// them here would make an explicitly bound Word/Presentation group fail at
// parse time instead of falling back to the default routing that covers them.
func TestMinerUFileTypesExcludeLegacyBinaryOffice(t *testing.T) {
	engine := mineruEngine{}
	rejected := map[string]bool{"doc": true, "ppt": true, "xls": true}
	for _, ft := range engine.FileTypes(false) {
		if rejected[ft] {
			t.Fatalf("mineru engine must not claim %q: the self-hosted API rejects it", ft)
		}
	}
}
