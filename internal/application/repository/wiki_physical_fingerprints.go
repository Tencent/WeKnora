package repository

import (
	"context"
	"sort"
)

// WikiPhysicalSourceFingerprints copies fingerprints from the already verified
// generation snapshot, not source bodies. This diagnostic identity never grants
// read/publication authority and never replaces the existing fresh checks.
// The input hash includes identity plus source chunks, so identity changes also
// invalidate it even if the displayed text happens to stay identical.
func WikiPhysicalSourceFingerprints(ctx context.Context, ids []string) (revision, inputs string, ok bool) {
	p, present := ctx.Value(wikiGenerationProofKey{}).(*wikiGenerationProof)
	if !present || p == nil {
		return "", "", false
	}
	return wikiPhysicalProofFingerprints(p, ids)
}

func wikiPhysicalProofFingerprints(p *wikiGenerationProof, ids []string) (revision, inputs string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ids = append([]string(nil), ids...)
	if len(ids) == 0 {
		for id := range p.Sources {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	versions := make(map[string]string, len(ids))
	sources := make(map[string]string, len(ids))
	for _, id := range ids {
		v, exists := p.Epochs[id]
		source, found := p.Sources[id]
		if !exists || !found || v == "" || source == "" {
			return "", "", false
		}
		versions[id], sources[id] = v, source
	}
	if len(sources) == 0 {
		return "", "", false
	}
	return wikiDigest(versions), wikiDigest(sources), true
}
