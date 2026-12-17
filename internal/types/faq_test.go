package types

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestCalculateFAQContentHash_NormalizeIsApplied(t *testing.T) {
	// The core bug: CalculateFAQContentHash must normalize the input so that
	// sanitized-only data and pre-normalized data produce the same hash.
	meta := &FAQChunkMetadata{
		StandardQuestion: "  你好，World？ ",
		SimilarQuestions: []string{"Hello World", "hello world"},
		Answers:          []string{"answer1"},
		AnswerStrategy:   AnswerStrategyAll,
		Version:          1,
	}

	// Path 1: what SetFAQMetadata does (normalize first, then hash)
	normalized := meta.Normalize()
	hashFromNormalized := CalculateFAQContentHash(normalized)

	// Path 2: what calculateReplaceOperations does (hash directly from sanitized data)
	sanitized := &FAQChunkMetadata{
		StandardQuestion: "  你好，World？ ",
		SimilarQuestions: []string{"Hello World", "hello world"},
		Answers:          []string{"answer1"},
		AnswerStrategy:   AnswerStrategyAll,
		Version:          1,
	}
	sanitized.Sanitize()
	hashFromSanitized := CalculateFAQContentHash(sanitized)

	if hashFromNormalized != hashFromSanitized {
		t.Errorf("Hash mismatch between write and read paths:\n  write (normalized first): %s\n  read  (sanitized only):   %s",
			hashFromNormalized, hashFromSanitized)
	}
}

func TestCalculateFAQContentHash_ConsistentViaSetFAQMetadata(t *testing.T) {
	// Simulate the full write path then read-path comparison
	meta := &FAQChunkMetadata{
		StandardQuestion: "如何退款？",
		SimilarQuestions: []string{"怎么退款", "退款流程"},
		Answers:          []string{"请联系客服"},
		AnswerStrategy:   AnswerStrategyAll,
		Version:          1,
		Source:           "faq",
	}

	// Write path: SetFAQMetadata stores ContentHash
	chunk := &Chunk{}
	if err := chunk.SetFAQMetadata(meta); err != nil {
		t.Fatalf("SetFAQMetadata failed: %v", err)
	}
	if chunk.ContentHash == "" {
		t.Fatal("SetFAQMetadata did not set ContentHash")
	}

	// Read path: calculateReplaceOperations calls sanitize + CalculateFAQContentHash
	readMeta := &FAQChunkMetadata{
		StandardQuestion: "如何退款？",
		SimilarQuestions: []string{"怎么退款", "退款流程"},
		Answers:          []string{"请联系客服"},
		AnswerStrategy:   AnswerStrategyAll,
		Version:          1,
		Source:           "faq",
	}
	readMeta.Sanitize()
	readHash := CalculateFAQContentHash(readMeta)

	if chunk.ContentHash != readHash {
		t.Errorf("Hash mismatch between SetFAQMetadata and direct CalculateFAQContentHash:\n  SetFAQMetadata:           %s\n  CalculateFAQContentHash:  %s",
			chunk.ContentHash, readHash)
	}
}

func TestCalculateFAQContentHash_CaseAndPunctuationInvariant(t *testing.T) {
	meta1 := &FAQChunkMetadata{
		StandardQuestion: "Hello World?",
		Answers:          []string{"answer"},
	}
	meta2 := &FAQChunkMetadata{
		StandardQuestion: "hello world？",
		Answers:          []string{"answer"},
	}

	hash1 := CalculateFAQContentHash(meta1)
	hash2 := CalculateFAQContentHash(meta2)

	if hash1 != hash2 {
		t.Errorf("Hash should be case/punctuation invariant after normalization:\n  %q -> %s\n  %q -> %s",
			meta1.StandardQuestion, hash1, meta2.StandardQuestion, hash2)
	}
}

func TestCalculateFAQContentHash_TraditionalSimplifiedInvariant(t *testing.T) {
	meta1 := &FAQChunkMetadata{
		StandardQuestion: "如何退款",
		Answers:          []string{"请联系客服"},
	}
	meta2 := &FAQChunkMetadata{
		StandardQuestion: "如何退款",            // simplified
		Answers:          []string{"請聯繫客服"}, // traditional in answers — answers only sanitize, not normalize
	}

	// Questions should normalize, but answers only sanitize.
	// So answers in traditional vs simplified WILL produce different hashes (by design).
	// But standard questions with t2s should match.
	metaTraditionalQ := &FAQChunkMetadata{
		StandardQuestion: "開發環境",
		Answers:          []string{"answer"},
	}
	metaSimplifiedQ := &FAQChunkMetadata{
		StandardQuestion: "开发环境",
		Answers:          []string{"answer"},
	}

	hashTrad := CalculateFAQContentHash(metaTraditionalQ)
	hashSimp := CalculateFAQContentHash(metaSimplifiedQ)

	if hashTrad != hashSimp {
		t.Errorf("Hash should be traditional/simplified invariant for questions:\n  traditional: %s\n  simplified:  %s",
			hashTrad, hashSimp)
	}

	_ = meta1
	_ = meta2
}

func TestCalculateFAQContentHash_SortInvariant(t *testing.T) {
	meta1 := &FAQChunkMetadata{
		StandardQuestion: "问题",
		SimilarQuestions: []string{"a", "b", "c"},
		Answers:          []string{"x", "y", "z"},
	}
	meta2 := &FAQChunkMetadata{
		StandardQuestion: "问题",
		SimilarQuestions: []string{"c", "a", "b"},
		Answers:          []string{"z", "x", "y"},
	}

	hash1 := CalculateFAQContentHash(meta1)
	hash2 := CalculateFAQContentHash(meta2)

	if hash1 != hash2 {
		t.Errorf("Hash should be order-invariant for similar questions and answers:\n  order1: %s\n  order2: %s",
			hash1, hash2)
	}
}

func TestCalculateFAQContentHash_NilAndEmpty(t *testing.T) {
	if h := CalculateFAQContentHash(nil); h != "" {
		t.Errorf("Expected empty hash for nil, got %s", h)
	}

	meta := &FAQChunkMetadata{}
	h := CalculateFAQContentHash(meta)
	if h == "" {
		t.Error("Expected non-empty hash for empty metadata (still has delimiters)")
	}
}

func TestCalculateFAQContentHash_FullWidthHalfWidthInvariant(t *testing.T) {
	metaFull := &FAQChunkMetadata{
		StandardQuestion: "Ｈｅｌｌｏ　Ｗｏｒｌｄ",
		Answers:          []string{"answer"},
	}
	metaHalf := &FAQChunkMetadata{
		StandardQuestion: "hello world",
		Answers:          []string{"answer"},
	}

	hashFull := CalculateFAQContentHash(metaFull)
	hashHalf := CalculateFAQContentHash(metaHalf)

	if hashFull != hashHalf {
		t.Errorf("Hash should be fullwidth/halfwidth invariant:\n  fullwidth: %s\n  halfwidth: %s",
			hashFull, hashHalf)
	}
}

func TestCalculateFAQContentHash_SeparatorCollisionFixed(t *testing.T) {
	// 半角逗号在答案内曾与“拆成两个答案”碰撞出同一 hash（上游 issue 场景）
	metaOneAnswer := &FAQChunkMetadata{
		StandardQuestion: "如何重置设备",
		Answers:          []string{"先打开设置,然后点击重置"},
	}
	metaTwoAnswers := &FAQChunkMetadata{
		StandardQuestion: "如何重置设备",
		Answers:          []string{"先打开设置", "然后点击重置"},
	}
	if CalculateFAQContentHash(metaOneAnswer) == CalculateFAQContentHash(metaTwoAnswers) {
		t.Error("a comma inside one answer must not collide with a two-answer FAQ")
	}

	// 竖线曾让内容“串到”相邻字段：标准问含 "|" 时与相似问列表碰撞
	metaPipeInStdQ := &FAQChunkMetadata{
		StandardQuestion: "q|a",
		Answers:          []string{"b"},
	}
	metaPipeInSimilar := &FAQChunkMetadata{
		StandardQuestion: "q",
		SimilarQuestions: []string{"a"},
		Answers:          []string{"b"},
	}
	if CalculateFAQContentHash(metaPipeInStdQ) == CalculateFAQContentHash(metaPipeInSimilar) {
		t.Error("a pipe in the standard question must not collide with a similar-question split")
	}
}

func TestCalculateLegacyFAQContentHash_MatchesLegacyConcat(t *testing.T) {
	// 旧版编码："|" 分隔字段、"," 分隔数组项、不转义、数组排序
	meta := &FAQChunkMetadata{
		StandardQuestion:  "标准问",
		SimilarQuestions:  []string{"b", "a"},
		NegativeQuestions: []string{"n1"},
		Answers:           []string{"x", "y"},
	}
	sum := sha256.Sum256([]byte("标准问|a,b|n1|x,y"))
	expected := hex.EncodeToString(sum[:])
	if got := CalculateLegacyFAQContentHash(meta); got != expected {
		t.Fatalf("legacy hash mismatch:\n  got:  %s\n  want: %s", got, expected)
	}
}

func TestCalculateLegacyFAQContentHash_CollisionPairAmbiguous(t *testing.T) {
	// 旧版编码的真实碰撞对（上游 issue 场景）：答案 "先打开设置,然后点击重置"
	// （单个含逗号的答案）与 ["先打开设置", "然后点击重置"]（两个答案）
	// 的 legacy hash 相同。这正是不能拿一份内容的 legacy hash 去对照另一份
	// 内容存量 hash 判断“未变”的原因——两个旧碰撞对的 legacy hash 恒相等，
	// 比较结果无法区分“内容未变”与“内容落入同一碰撞对”。当前编码下
	// 同一对内容必须得到不同 hash。
	metaTwoAnswers := &FAQChunkMetadata{
		StandardQuestion: "如何重置设备",
		Answers:          []string{"先打开设置", "然后点击重置"},
	}
	metaOneAnswer := &FAQChunkMetadata{
		StandardQuestion: "如何重置设备",
		Answers:          []string{"先打开设置,然后点击重置"},
	}
	legacyTwo := CalculateLegacyFAQContentHash(metaTwoAnswers)
	legacyOne := CalculateLegacyFAQContentHash(metaOneAnswer)
	if legacyTwo != legacyOne {
		t.Fatalf("this pair must collide under the legacy encoding to document the ambiguity:\n  %s\n  %s",
			legacyTwo, legacyOne)
	}

	if CalculateFAQContentHash(metaTwoAnswers) == CalculateFAQContentHash(metaOneAnswer) {
		t.Error("the same pair must not collide under the current JSON encoding")
	}
}
