package requirementimpact

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

// 行指纹的输入包含字段名本身（rowFingerprint 对 values 的 key 逐个写入哈希）。
// 因此"列名变化"与"值变化"的影响范围不同，这是配置表增量语义的硬约束：
//
//   - 改一行的值且列名不变 → 只有该行换指纹（1 删 1 增），其余行复用；
//   - 改任意一个 column_json_name → 该 Sheet 每一行的 key 集合都变，
//     因此整页全部换指纹（N 删 N 增），等价于整 Sheet 重建。
//
// 后者会让 config_contract_revision 触发的重灌变成一次大范围重写，
// 属于预期行为，不是缺陷；若将来希望"改列名只影响该列"，必须先把
// 列名从指纹输入中剥离（例如按列序号 + 值哈希），那会改变行身份语义，
// 需要重新评估 PK-005。
func TestContractColumnRenameRebuildsWholeSheet(t *testing.T) {
	decl := func(descName string) []ContractSheet {
		return []ContractSheet{{Sheet: "表", Columns: []ContractColumn{
			{Excel: "ID", Name: "id"},
			{Excel: "名称", Name: "name"},
			{Excel: "描述", Name: descName},
		}}}
	}
	read := func(descName string) ConfigWorkbook {
		wb, err := ReadConfigWorkbookWithContract(bytes.NewReader(workbookBytes(t, map[string][][]string{
			"表": {{"ID", "名称", "描述"}, {"1", "a", "x"}, {"2", "b", "y"}, {"3", "c", "z"}},
		})), decl(descName))
		require.NoError(t, err)
		return wb
	}

	before := read("desc")
	after := read("remark")
	changes, err := Compare(before.Sheets[0].Snapshot, after.Sheets[0].Snapshot)
	require.NoError(t, err)
	require.Equal(t, 3, countKind(changes, "deleted"), "列名变化必须让整页旧行消失")
	require.Equal(t, 3, countKind(changes, "added"), "列名变化必须让整页新行出现")
}

// 反证：列名不变时，改值只影响该行，证明上面的整页重建来自列名参与指纹。
func TestContractValueChangeOnlyTouchesThatRow(t *testing.T) {
	decl := []ContractSheet{{Sheet: "表", Columns: []ContractColumn{
		{Excel: "ID", Name: "id"}, {Excel: "名称", Name: "name"}, {Excel: "描述", Name: "desc"},
	}}}
	read := func(desc1 string) ConfigWorkbook {
		wb, err := ReadConfigWorkbookWithContract(bytes.NewReader(workbookBytes(t, map[string][][]string{
			"表": {{"ID", "名称", "描述"}, {"1", "a", desc1}, {"2", "b", "y"}, {"3", "c", "z"}},
		})), decl)
		require.NoError(t, err)
		return wb
	}
	before, after := read("x"), read("x-changed")
	changes, err := Compare(before.Sheets[0].Snapshot, after.Sheets[0].Snapshot)
	require.NoError(t, err)
	require.Len(t, changes, 2)
	require.Equal(t, 1, countKind(changes, "deleted"))
	require.Equal(t, 1, countKind(changes, "added"))

	kept := 0
	oldIDs := map[string]bool{}
	for _, r := range before.Sheets[0].Snapshot.Rows {
		oldIDs[r.ID] = true
	}
	for _, r := range after.Sheets[0].Snapshot.Rows {
		if oldIDs[r.ID] {
			kept++
		}
	}
	require.Equal(t, 2, kept, "未改动行的指纹必须复用")
}

func countKind(changes []Change, kind string) int {
	n := 0
	for _, c := range changes {
		if c.Kind == kind {
			n++
		}
	}
	return n
}
