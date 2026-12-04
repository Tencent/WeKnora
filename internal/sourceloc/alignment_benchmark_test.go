package sourceloc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// Unique row prefixes exercise the indexed path; shared prefixes deliberately
// retain its worst-case candidate comparisons rather than assuming linear time.
func BenchmarkAlignRowIndex(b *testing.B) {
	for _, shared := range []bool{false, true} {
		name := "unique_prefix"
		if shared {
			name = "shared_prefix"
		}
		b.Run(name, func(b *testing.B) {
			var document strings.Builder
			units := make([]Unit, 2000)
			for i := range units {
				text := fmt.Sprintf("row-%04d value-%04d", i, i)
				if shared {
					text = strings.Repeat("shared", 8) + text
				}
				fmt.Fprintln(&document, text)
				units[i] = Unit{
					Text: text,
					Locator: types.SourceLocator{
						Type: "sheet", Sheet: "CSV", RowStart: i + 2, RowEnd: i + 2,
					},
				}
			}
			markdown := document.String()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if got := Align(markdown, units); len(got) != len(units) {
					b.Fatalf("aligned %d of %d rows", len(got), len(units))
				}
			}
		})
	}
}
