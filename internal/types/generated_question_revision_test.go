package types

import "testing"

func TestQuestionRegenerationPreservesHeadingLevel(t *testing.T) {
	chunk := &Chunk{}
	if err := chunk.SetDocumentMetadata(&DocumentChunkMetadata{PrimaryLevel: 3}); err != nil {
		t.Fatal(err)
	}
	if err := chunk.SetDocumentMetadata(&DocumentChunkMetadata{
		GeneratedQuestions: []GeneratedQuestion{{ID: "q1", Question: "Which cartridge?"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := PrimaryHeadingLevel(chunk.Metadata); got != 3 {
		t.Fatalf("got heading level %d after question regeneration, want 3", got)
	}
}

func TestDocumentChunkMetadataQuestionRevision(t *testing.T) {
	oldRevision := 1
	currentRevision := 2
	meta := &DocumentChunkMetadata{
		GeneratedQuestionsRevision: oldRevision,
		GeneratedQuestions: []GeneratedQuestion{
			{ID: "old", Question: "old question"},
			{ID: "current", Question: "current question", ContentRevision: &currentRevision},
		},
	}

	questions := meta.GetQuestionStrings()
	if len(questions) != 2 {
		t.Fatalf("all retrieval questions should remain available, got %v", questions)
	}
	if !meta.IsQuestionCurrent(meta.GeneratedQuestions[0], oldRevision) {
		t.Fatal("legacy question should use the metadata-level revision")
	}
	if meta.IsQuestionCurrent(meta.GeneratedQuestions[0], currentRevision) {
		t.Fatal("legacy question should still be identifiable as based on an older revision")
	}
}
