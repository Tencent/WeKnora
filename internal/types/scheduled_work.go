package types

import "time"

// ScheduledWork is a snapshot of tasks parked in the queue's scheduled state,
// grouped by what they belong to. Each group keeps the distinct instants its
// work is due to run.
type ScheduledWork struct {
	// Knowledge maps a knowledge ID to the due instants of its scheduled
	// per-knowledge tasks (summary, question, graph, multimodal, ...).
	Knowledge map[string][]time.Time
	// KnowledgeBases maps a knowledge base ID to the due instants of KB-scoped
	// scheduled tasks (wiki ingest / finalize).
	KnowledgeBases map[string][]time.Time
}

// AddKnowledge records due as a scheduled instant for knowledge id.
func (w *ScheduledWork) AddKnowledge(id string, due time.Time) {
	if id == "" {
		return
	}
	if w.Knowledge == nil {
		w.Knowledge = make(map[string][]time.Time)
	}
	w.Knowledge[id] = appendDistinctInstant(w.Knowledge[id], due)
}

// AddKnowledgeBase records due as a scheduled instant for knowledge base id.
func (w *ScheduledWork) AddKnowledgeBase(id string, due time.Time) {
	if id == "" {
		return
	}
	if w.KnowledgeBases == nil {
		w.KnowledgeBases = make(map[string][]time.Time)
	}
	w.KnowledgeBases[id] = appendDistinctInstant(w.KnowledgeBases[id], due)
}

// KnowledgeDueAt reports whether the knowledge has scheduled work due at t.
func (w ScheduledWork) KnowledgeDueAt(id string, t time.Time) bool {
	for _, due := range w.Knowledge[id] {
		if due.Equal(t) {
			return true
		}
	}
	return false
}

// appendDistinctInstant adds due unless an equal instant is already listed,
// keeping one slice short when many tasks for one group share the same due.
func appendDistinctInstant(times []time.Time, due time.Time) []time.Time {
	for _, existing := range times {
		if existing.Equal(due) {
			return times
		}
	}
	return append(times, due)
}
