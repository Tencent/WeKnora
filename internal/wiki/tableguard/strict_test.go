package tableguard

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const spec = "# Specification\n" +
	"\n" +
	"| ID | Condition | Value |\n" +
	"| --- | --- | --- |\n" +
	"| A01 | cold | 001.20% |\n" +
	"| A01 | hot | 2026-12-03 |\n" +
	"| B_2 | code | `CFG_01` |\n" +
	"| C03 | note | a\\|b |\n" +
	"| D04 | limit | 10 ms |\n"

func TestStrictTablesRejectEveryLostOrChangedFact(t *testing.T) {
	cases := map[string]string{
		"exactly twenty percent": strings.Replace(spec, "| D04 | limit | 10 ms |\n", "", 1),
		"same ID merged":         strings.Replace(spec, "| A01 | hot | 2026-12-03 |\n", "", 1),
		"other column numeric":   strings.Replace(spec, "001.20%", "1.20%", 1),
		"date":                   strings.Replace(spec, "2026-12-03", "2026-12-04", 1),
		"code case":              strings.Replace(spec, "CFG_01", "cfg_01", 1),
		"unit":                   strings.Replace(spec, "10 ms", "10 s", 1),
		"renamed column":         strings.Replace(spec, "Condition", "Context", 1),
		"swapped headers":        strings.Replace(spec, "Condition | Value", "Value | Condition", 1),
		"section moved":          strings.Replace(spec, "Specification", "Other", 1),
		"removed table":          "# Specification\n\nAll values retained.",
	}
	for name, candidate := range cases {
		t.Run(name, func(t *testing.T) {
			err := Check(spec, candidate)
			require.ErrorIs(t, err, ErrChanged)
			require.NotContains(t, err.Error(), "001.20%")
		})
	}
	duplicate := spec + "| A01 | cold | 001.20% |\n"
	require.ErrorIs(t, Check(duplicate, spec), ErrChanged, "multiplicity is a fact")
}

func TestStrictTablesPermitPresentationReflowAndNewFacts(t *testing.T) {
	require.NoError(t, Check(spec, spec))
	require.NoError(t, Check(spec, spec+"| E05 | added | 0007 |\n"))
	require.NoError(t, Check(spec, strings.Replace(spec, "| A01 | cold |", "| **A01** | cold |", 1)))
	require.NoError(
		t,
		Check(
			spec,
			strings.Replace(
				spec,
				"| A01 | cold | 001.20% |\n| A01 | hot | 2026-12-03 |",
				"| A01 | hot | 2026-12-03 |\n| A01 | cold | 001.20% |",
				1,
			),
		),
	)
	require.NoError(t, Check("prose | data", "updated prose"))
}

func TestStrictTablesKeepReferenceTargetsAndRejectAmbiguity(t *testing.T) {
	linked := strings.Replace(spec, "10 ms", "[10 ms](https://source.invalid/spec-v1)", 1)
	require.ErrorIs(t, Check(linked, strings.Replace(linked, "spec-v1", "spec-v2", 1)), ErrChanged)
	require.ErrorIs(
		t,
		Check(
			spec,
			strings.Replace(spec, "| D04 | limit | 10 ms |", "| D04 | limit | 10 ms | SECRET_EXTRA |", 1),
		),
		ErrUnsupported,
	)
	require.ErrorIs(
		t,
		Check(spec, strings.Replace(spec, "| D04 | limit | 10 ms |", "| D04 | limit |", 1)),
		ErrUnsupported,
	)
	require.ErrorIs(t, Check("<table><tr><td>001</td></tr></table>", "text"), ErrUnsupported)
	require.NoError(t, Check("```md\n"+spec+"```\n", "prose"), "code examples are not data tables")
}
