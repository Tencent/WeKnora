package dataset

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func testBundle(t *testing.T) *Bundle {
	t.Helper()
	citation := Citation{RepositorySHA: strings.Repeat("a", 40), Path: "spec.md", LineStart: 1, LineEnd: 2}
	text := "specification: 00123 = 12.50%"
	digest := sha256.Sum256([]byte(text))
	return &Bundle{
		SchemaVersion: 1,
		Questions: []Question{{
			ID: "q", Kind: "answerable", Question: "What is the exact rate?",
			ReferenceAnswer: "12.50%", RelevantPassageIDs: []string{"p"}, ExpectedCitations: []Citation{citation},
			ExpectedAccess: "allow", Modes: []string{"hybrid"},
			ReviewStatus: "REVIEW_REQUIRED", ExecutionStatus: "NOT_RUN",
		}},
		Corpus: []Passage{{ID: "p", Text: text, Source: citation, ContentSHA256: hex.EncodeToString(digest[:])}},
	}
}

func TestJSONLRoundTripVersionAndEvidence(t *testing.T) {
	b := testBundle(t)
	version, err := b.Version()
	if err != nil {
		t.Fatal(err)
	}
	q, c, err := b.Export()
	if err != nil {
		t.Fatal(err)
	}
	actual, err := Parse(bytes.NewReader(q), bytes.NewReader(c))
	if err != nil {
		t.Fatal(err)
	}
	after, err := actual.Version()
	if err != nil || after != version || actual.Corpus[0].Text != b.Corpus[0].Text ||
		actual.Questions[0].ReviewStatus != "REVIEW_REQUIRED" {
		t.Fatalf("version, content or review metadata changed: %v", err)
	}
	actual.Questions[0].ReferenceAnswer = "changed"
	changed, err := actual.Version()
	if err != nil || changed == version {
		t.Fatal("answer changes must create another immutable version")
	}
}

func TestJSONLRejectsAmbiguousOrIncompleteData(t *testing.T) {
	for name, mutate := range map[string]func(*Bundle){
		"missing evidence":     func(b *Bundle) { b.Questions[0].RelevantPassageIDs = []string{"missing"} },
		"repeated question":    func(b *Bundle) { b.Questions = append(b.Questions, b.Questions[0]) },
		"repeated corpus":      func(b *Bundle) { b.Corpus = append(b.Corpus, b.Corpus[0]) },
		"wrong content hash":   func(b *Bundle) { b.Corpus[0].Text = "changed" },
		"unversioned citation": func(b *Bundle) { b.Corpus[0].Source.RepositorySHA = "" },
		"credential in URL":    func(b *Bundle) { b.Corpus[0].Source.URL = "https://user:secret@example.invalid/doc" },
		"invalid mode":         func(b *Bundle) { b.Questions[0].Modes = []string{"keyword|bm25"} },
		"denied positive":      func(b *Bundle) { b.Questions[0].ExpectedAccess = "deny" },
		"missing permission actor": func(b *Bundle) {
			q := &b.Questions[0]
			q.Kind, q.ExpectedAccess = "permission-denied", "deny"
			q.RelevantPassageIDs, q.ExpectedCitations = nil, nil
			q.ForbiddenPassageIDs = []string{"p"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := testBundle(t)
			mutate(b)
			if b.Validate() == nil {
				t.Fatal("invalid dataset accepted")
			}
		})
	}
}

func TestJSONLStrictInputAndLimits(t *testing.T) {
	b := testBundle(t)
	q, c, err := b.Export()
	if err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string][]byte{
		"duplicate keys":        []byte(`{"id":"q","id":"hidden"}`),
		"duplicate nested keys": []byte(`{"source":{"path":"a","path":"b"}}`),
		"unknown fields":        []byte(`{"PRIVATE_SECRET":"secret"}`),
		"trailing JSON":         append(append([]byte(nil), bytes.TrimSpace(q)...), []byte(` {}`)...),
		"non-object":            []byte(`[]`),
		"null":                  []byte(`null`),
		"invalid UTF8":          {0xff, '\n'},
		"oversized line":        []byte(strings.Repeat("x", MaxLineBytes+1)),
		"oversized file":        []byte(strings.Repeat("\n", MaxJSONLBytes+1)),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(bytes.NewReader(input), bytes.NewReader(c))
			if err == nil || strings.Contains(err.Error(), "PRIVATE_SECRET") ||
				strings.Contains(err.Error(), "hidden") {
				t.Fatal("input accepted or private input leaked")
			}
		})
	}
}

// This validates the existing draft, not real business relevance or permissions.
func TestRepositoryDraft300PreservesNegativeAndPermissionQuestions(t *testing.T) {
	root := "../../../docs/development/upstream-v091-integration/evaluation/"
	q, err := os.Open(root + "enterprise-dev-300.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q.Close(); err != nil {
			t.Errorf("close draft questions: %v", err)
		}
	})
	c, err := os.Open(root + "corpus.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("close draft corpus: %v", err)
		}
	})
	b, err := Parse(q, c)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, question := range b.Questions {
		counts[question.Kind]++
		if question.ReviewStatus != "REVIEW_REQUIRED" || question.ExecutionStatus != "NOT_RUN" {
			t.Fatal("draft review/execution metadata changed")
		}
	}
	if len(b.Questions) != 300 || counts["answerable"] != 240 ||
		counts["no-answer"] != 30 || counts["permission-denied"] != 30 {
		t.Fatal("draft questions lost or reclassified")
	}
	raw, err := json.Marshal(b)
	if err != nil || !bytes.Contains(raw, []byte("forbidden_passage_ids")) {
		t.Fatal("permission evidence lost")
	}
}
