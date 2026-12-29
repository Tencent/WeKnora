package types

// EvaluationDataset contains the passages to index and the labeled questions to score.
type EvaluationDataset struct {
	Corpus  []string
	QAPairs []*QAPair
}

// QAPair represents a complete QA example with question, related passages and answer
type QAPair struct {
	QID      int      // Question ID
	Question string   // Question text
	PIDs     []int    // Related passage IDs
	Passages []string // Passage texts
	AID      int      // Answer ID
	Answer   string   // Answer text
}
