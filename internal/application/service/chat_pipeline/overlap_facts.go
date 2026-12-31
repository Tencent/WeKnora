package chatpipeline

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

var (
	// Keep signs, decimal parts and percentages together even in spaced OCR output.
	overlapNumber = regexp.MustCompile(`(?:[+−-] *)?\p{Nd}+(?:[.,]\p{Nd}+)*(?: *[%％])?`)
	// A short affirmative phrase may also be a substring of its negation.
	overlapNegation = regexp.MustCompile(`不|未|没有|禁止|\b(?:no|not|never|without)\b|n[’']t\b`)
)

// Cache comparisons per passage. TokenizeSimple intentionally omits single
// characters and word order for retrieval, but both matter for deduplication.
type overlapEntry struct {
	norm    string
	result  *types.SearchResult
	tokens  map[string]struct{}
	numbers []string
	negated bool
	bounded string
	wording string
}

func (e *overlapEntry) tokenSet() map[string]struct{} {
	if e.tokens == nil {
		e.tokens = searchutil.TokenizeSimple(e.result.Content)
	}
	return e.tokens
}

// Read numbers in order, including repetitions and single digits.
func (e *overlapEntry) readFacts() {
	if e.numbers != nil {
		return
	}
	e.negated = overlapNegation.MatchString(e.norm)
	e.numbers = overlapNumber.FindAllString(e.norm, -1)
	if e.numbers == nil {
		e.numbers = []string{} // Cache a negative result too.
	}
}

// Mark both ends of every numeric value for substring checks. This prevents
// "warranty: 3" matching "warranty: 30, exchange: 3", even though 3 occurs
// elsewhere. A later whole occurrence of "warranty: 3" still counts.
func (e *overlapEntry) boundedNumbers() string {
	if e.bounded == "" {
		e.bounded = overlapNumber.ReplaceAllString(e.norm, "\x00${0}\x00")
	}
	return e.bounded
}

func (e *overlapEntry) coversFacts(other *overlapEntry, literalExcerpt bool) bool {
	e.readFacts()
	other.readFacts()
	if e.negated != other.negated {
		return false
	}
	if slices.Equal(e.numbers, other.numbers) {
		return true
	}
	// Only a literal excerpt can be covered by a passage with extra numbers.
	return literalExcerpt && len(e.numbers) > len(other.numbers) &&
		strings.Contains(e.boundedNumbers(), other.boundedNumbers())
}

// Identical token sets can reverse the roles in a sentence. Compare the
// original order, ignoring differences in spacing and punctuation.
func (e *overlapEntry) orderedWording() string {
	if e.wording == "" {
		e.wording = strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) || unicode.IsPunct(r) {
				return -1
			}
			return r
		}, e.norm)
	}
	return e.wording
}
