// Package dataset validates and versions evaluation data without running models
// or reading source systems. Admission does not assert business review or access.
package dataset

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// MaxJSONLBytes bounds each imported JSONL file.
	MaxJSONLBytes = 8 << 20
	// MaxLineBytes bounds one JSONL object before decoding.
	MaxLineBytes = 1 << 20
	// MaxQuestions bounds one evaluation dataset.
	MaxQuestions = 10000
	// MaxPassages bounds its isolated corpus.
	MaxPassages = 50000
)

var libraryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidName accepts storage identifiers, never filesystem paths.
func ValidName(id string) bool { return id != "default" && libraryName.MatchString(id) }

// ValidVersion accepts a canonical SHA-256 content digest.
func ValidVersion(version string) bool {
	if len(version) != 64 || strings.ToLower(version) != version {
		return false
	}
	_, err := hex.DecodeString(version)
	return err == nil
}

// Citation pins original evidence to a repository or document version.
type Citation struct {
	RepositorySHA   string `json:"repository_sha,omitempty"`
	Path            string `json:"path,omitempty"`
	LineStart       int    `json:"line_start,omitempty"`
	LineEnd         int    `json:"line_end,omitempty"`
	URL             string `json:"url,omitempty"`
	DocumentID      string `json:"document_id,omitempty"`
	DocumentVersion string `json:"document_version,omitempty"`
}

// PermissionFixture describes isolated actors; it grants no actual permissions.
type PermissionFixture struct {
	ActorScope          string `json:"actor_scope"`
	TargetScope         string `json:"target_scope"`
	RequiresPrivateCopy bool   `json:"requires_private_copy"`
}

// Question retains answer, evidence, negative-case and review expectations.
type Question struct {
	ID                  string             `json:"id"`
	Kind                string             `json:"kind"`
	Question            string             `json:"question"`
	ReferenceAnswer     string             `json:"reference_answer"`
	RelevantPassageIDs  []string           `json:"relevant_passage_ids"`
	ForbiddenPassageIDs []string           `json:"forbidden_passage_ids,omitempty"`
	ExpectedCitations   []Citation         `json:"expected_citations"`
	ExpectedAccess      string             `json:"expected_access"`
	Fixture             *PermissionFixture `json:"fixture,omitempty"`
	Modes               []string           `json:"modes"`
	ReviewStatus        string             `json:"review_status"`
	ExecutionStatus     string             `json:"execution_status"`
	Provenance          string             `json:"provenance"`
}

// Passage is a hash-checked corpus record, including unrelated distractors.
type Passage struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Text          string   `json:"text"`
	Source        Citation `json:"source"`
	FixtureScope  string   `json:"fixture_scope"`
	ContentSHA256 string   `json:"content_sha256"`
}

// Bundle is immutable version material. Order is significant for bounded runs
// and retrieval tie handling; it is intentionally retained in the digest.
type Bundle struct {
	SchemaVersion int        `json:"schema_version"`
	Questions     []Question `json:"questions"`
	Corpus        []Passage  `json:"corpus"`
}

// Parse validates two bounded JSONL streams without accessing their sources.
func Parse(questions, corpus io.Reader) (*Bundle, error) {
	q, err := readLines[Question](questions, MaxQuestions)
	if err != nil {
		return nil, fmt.Errorf("questions: %w", err)
	}
	c, err := readLines[Passage](corpus, MaxPassages)
	if err != nil {
		return nil, fmt.Errorf("corpus: %w", err)
	}
	b := &Bundle{SchemaVersion: 1, Questions: q, Corpus: c}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	return b, nil
}

func readLines[T any](reader io.Reader, maxRecords int) ([]T, error) {
	if reader == nil {
		return nil, errors.New("missing JSONL input")
	}
	raw, err := io.ReadAll(io.LimitReader(reader, MaxJSONLBytes+1))
	if err != nil {
		return nil, errors.New("unable to read JSONL input")
	}
	if len(raw) > MaxJSONLBytes || !utf8.Valid(raw) {
		return nil, errors.New("JSONL input exceeds byte limit or is not UTF-8")
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 4096), MaxLineBytes+1)
	var records []T
	for line := 1; scanner.Scan(); line++ {
		data := bytes.TrimSpace(scanner.Bytes())
		if len(data) == 0 {
			continue
		}
		if len(data) > MaxLineBytes || len(records) >= maxRecords {
			return nil, fmt.Errorf("record or line limit exceeded at line %d", line)
		}
		var record T
		if err := strictJSON(data, &record); err != nil {
			// Decoder errors may echo arbitrary input fields: never return them.
			return nil, fmt.Errorf("invalid JSON object at line %d", line)
		}
		records = append(records, record)
	}
	if scanner.Err() != nil {
		return nil, errors.New("unable to scan JSONL within line limit")
	}
	return records, nil
}

func strictJSON(raw []byte, value any) error {
	if len(raw) == 0 || raw[0] != '{' {
		return errors.New("expected object")
	}
	keys := json.NewDecoder(bytes.NewReader(raw))
	keys.UseNumber()
	if err := uniqueJSONKeys(keys, 0); err != nil {
		return err
	}
	if _, err := keys.Token(); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(value)
}

func uniqueJSONKeys(d *json.Decoder, depth int) error {
	if depth > 32 {
		return errors.New("JSON nesting limit")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || seen[name] {
				return errors.New("duplicate object key")
			}
			seen[name] = true
			if err := uniqueJSONKeys(d, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
	case json.Delim('['):
		for d.More() {
			if err := uniqueJSONKeys(d, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
	}
	return err
}

func validID(id string) bool {
	return id != "" && len(id) <= 200 && strings.TrimSpace(id) == id && !strings.ContainsAny(id, "\x00\r\n")
}

func validCitation(c Citation) bool {
	if c.RepositorySHA != "" {
		if len(c.RepositorySHA) != 40 && len(c.RepositorySHA) != 64 {
			return false
		}
		_, err := hex.DecodeString(c.RepositorySHA)
		if err != nil || c.Path == "" || c.LineStart < 1 || c.LineEnd < c.LineStart {
			return false
		}
	} else if c.DocumentID == "" || c.DocumentVersion == "" {
		return false
	}
	if c.URL != "" {
		u, err := url.Parse(c.URL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return false
		}
	}
	return true
}

// ValidatePassageCorpus checks typed source records without fetching sources.
func ValidatePassageCorpus(corpus []Passage) error {
	_, err := validatePassageCorpus(corpus)
	return err
}

func validatePassageCorpus(corpus []Passage) (map[string]Passage, error) {
	if len(corpus) == 0 || len(corpus) > MaxPassages {
		return nil, errors.New("invalid corpus record count")
	}
	passages := make(map[string]Passage, len(corpus))
	for i, p := range corpus {
		if !validID(p.ID) || strings.TrimSpace(p.Text) == "" || !validCitation(p.Source) {
			return nil, fmt.Errorf("invalid corpus identity, text or versioned source at record %d", i+1)
		}
		if _, exists := passages[p.ID]; exists {
			return nil, fmt.Errorf("duplicate corpus ID at record %d", i+1)
		}
		digest := sha256.Sum256([]byte(p.Text))
		if p.ContentSHA256 != hex.EncodeToString(digest[:]) {
			return nil, fmt.Errorf("corpus content digest mismatch at record %d", i+1)
		}
		passages[p.ID] = p
	}
	return passages, nil
}

// Validate checks evidence references and preserves distinct negative cases.
func (b *Bundle) Validate() error {
	if b == nil || b.SchemaVersion != 1 || len(b.Questions) == 0 || len(b.Questions) > MaxQuestions ||
		len(b.Corpus) == 0 || len(b.Corpus) > MaxPassages {
		return errors.New("invalid schema version or dataset record counts")
	}
	passages, err := validatePassageCorpus(b.Corpus)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for i, q := range b.Questions {
		if !validID(q.ID) || ids[q.ID] || strings.TrimSpace(q.Question) == "" ||
			len(q.Modes) == 0 || q.ReviewStatus == "" {
			return fmt.Errorf("invalid question identity, modes or review metadata at record %d", i+1)
		}
		ids[q.ID] = true
		modes := map[string]bool{}
		for _, mode := range q.Modes {
			valid := false
			switch mode {
			case "keyword", "bm25", "vector", "hybrid", "rerank", "rag", "wiki", "wiki+rag", "go-mcp":
				valid = true
			}
			if modes[mode] || !valid {
				return fmt.Errorf("invalid or duplicate evaluation mode at question %d", i+1)
			}
			modes[mode] = true
		}
		refs := map[string]bool{}
		for _, list := range [][]string{q.RelevantPassageIDs, q.ForbiddenPassageIDs} {
			for _, id := range list {
				if _, exists := passages[id]; !exists || refs[id] {
					return fmt.Errorf("missing, duplicate or conflicting passage reference at question %d", i+1)
				}
				refs[id] = true
			}
		}
		for _, citation := range q.ExpectedCitations {
			if !validCitation(citation) {
				return fmt.Errorf("invalid expected versioned citation at question %d", i+1)
			}
		}
		switch q.Kind {
		case "answerable":
			if q.ExpectedAccess != "allow" || strings.TrimSpace(q.ReferenceAnswer) == "" ||
				len(q.RelevantPassageIDs) == 0 || len(q.ExpectedCitations) == 0 || len(q.ForbiddenPassageIDs) != 0 {
				return fmt.Errorf("incomplete answer or evidence at question %d", i+1)
			}
		case "no-answer":
			if q.ExpectedAccess != "allow" || len(refs) != 0 || len(q.ExpectedCitations) != 0 {
				return fmt.Errorf("no-answer evidence conflicts at question %d", i+1)
			}
		case "permission-denied":
			if q.ExpectedAccess != "deny" || len(q.RelevantPassageIDs) != 0 || len(q.ExpectedCitations) != 0 ||
				len(q.ForbiddenPassageIDs) == 0 || q.Fixture == nil || q.Fixture.ActorScope == "" ||
				q.Fixture.TargetScope == "" || q.Fixture.ActorScope == q.Fixture.TargetScope {
				return fmt.Errorf("incomplete permission fixture at question %d", i+1)
			}
		default:
			return fmt.Errorf("unknown question kind at question %d", i+1)
		}
	}
	return nil
}

// Version hashes all immutable material, including evidence and record order.
func (b *Bundle) Version() (string, error) {
	if err := b.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

// Export produces canonical JSONL streams that retain the same content version.
func (b *Bundle) Export() (questions, corpus []byte, err error) {
	if err = b.Validate(); err != nil {
		return nil, nil, err
	}
	var q, c bytes.Buffer
	qe, ce := json.NewEncoder(&q), json.NewEncoder(&c)
	for _, row := range b.Questions {
		if err = qe.Encode(row); err != nil {
			return nil, nil, err
		}
	}
	for _, row := range b.Corpus {
		if err = ce.Encode(row); err != nil {
			return nil, nil, err
		}
	}
	return q.Bytes(), c.Bytes(), nil
}
