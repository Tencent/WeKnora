package types

import (
	"context"
	"sync"
)

// RetrievalScope dedupes retrieval accounting across one logical request.
//
// A single user question does not necessarily reach HybridSearch once. Agent
// tools and the plugin path fan a query out over several targets — by tag, by
// document, by KB — and call HybridSearch once per target. When the same
// document matches two targets it comes back twice, and counting both calls
// would report a document as retrieved twice for an answer that retrieved it
// once. See #5058: retrieve_requests is meant to be "how many requests landed
// on this document", not "how many sub-queries mentioned it".
//
// The scope is carried in the context rather than keyed off a request id: the
// MCP server, IM channels and background jobs all reach retrieval without an
// HTTP request, so a context value is the only carrier that covers every
// entry point.
//
// Only retrieve_requests is deduped. A document that matched two targets really
// did contribute chunks from both, so chunk hits keep accumulating; dropping
// them would understate how much of the document the answer actually saw.
type RetrievalScope struct {
	mu   sync.Mutex
	seen map[string]struct{}
}

type retrievalScopeKey struct{}

// WithRetrievalScope returns a context carrying a fresh scope. Call it once per
// logical request, at the point where fan-out begins, and pass the result to
// every sub-call. A second call replaces the scope rather than nesting it, so a
// handler that re-enters its own fan-out still opens one new scope per request.
func WithRetrievalScope(ctx context.Context) context.Context {
	return context.WithValue(ctx, retrievalScopeKey{}, &RetrievalScope{
		seen: make(map[string]struct{}, 8),
	})
}

// FirstSeenInScope records that knowledgeID was retrieved under this context and
// reports whether it is the first time.
//
// Returns true when there is no scope in the context, so a direct HybridSearch
// call (a test, a single-target lookup) counts exactly as it did before. An
// empty knowledgeID also returns true and is never recorded: an empty id means
// "unknown document", and two unknown documents are not the same document, so
// treating them as one would drop all but the first.
//
// Safe for concurrent use: callers fan out over goroutines that share one
// context, and all of them record through this method.
func FirstSeenInScope(ctx context.Context, knowledgeID string) bool {
	if knowledgeID == "" {
		return true
	}
	scope, ok := ctx.Value(retrievalScopeKey{}).(*RetrievalScope)
	if !ok || scope == nil {
		return true
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	if _, dup := scope.seen[knowledgeID]; dup {
		return false
	}
	scope.seen[knowledgeID] = struct{}{}
	return true
}
