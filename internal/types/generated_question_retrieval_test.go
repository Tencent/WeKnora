package types

import "testing"

func TestQuestionGenerationDisabledTreatsNilConfigAsOff(t *testing.T) {
	doc := &KnowledgeBase{ID: "doc", Type: "document"}
	if !QuestionGenerationDisabled(doc) {
		t.Fatal("nil question config must stay out of recall")
	}
	doc.QuestionGenerationConfig = &QuestionGenerationConfig{Enabled: true}
	if QuestionGenerationDisabled(doc) {
		t.Fatal("enabled switch must keep generated questions")
	}
	faq := &KnowledgeBase{ID: "faq", Type: KnowledgeBaseTypeFAQ}
	if QuestionGenerationDisabled(faq) {
		t.Fatal("FAQ similar questions must not be treated as generated questions")
	}
}

func TestIsGeneratedQuestionSource(t *testing.T) {
	if !IsGeneratedQuestionSource("chunk", "chunk-q1", ChunkSourceType) {
		t.Fatal("chunk-q1 is a generated question row")
	}
	if IsGeneratedQuestionSource("chunk", "chunk", ChunkSourceType) {
		t.Fatal("the chunk body itself is not a generated question")
	}
	if IsGeneratedQuestionSource("chunk", "chunk-q1", SummarySourceType) {
		t.Fatal("summary rows are not generated questions")
	}
}

func TestApplySkipGeneratedQuestions(t *testing.T) {
	rows := []*SearchResult{{KnowledgeBaseID: "off"}, {KnowledgeBaseID: "on"}, nil}
	ApplySkipGeneratedQuestions(rows, map[string]struct{}{"off": {}})
	if !rows[0].SkipGeneratedQuestions || rows[1].SkipGeneratedQuestions {
		t.Fatalf("skip flags = %v %v", rows[0].SkipGeneratedQuestions, rows[1].SkipGeneratedQuestions)
	}
}
