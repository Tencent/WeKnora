// Command requirement-impact generates a review-only report from local Excel files.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/Tencent/WeKnora/internal/requirementimpact"
)

func main() {
	var before, after requirementimpact.WorkbookVersion
	flag.StringVar(&before.Config, "before-config", "", "旧配置工作簿")
	flag.StringVar(&after.Config, "after-config", "", "新配置工作簿")
	flag.StringVar(&before.Requirement, "before-prd", "", "带回归引用页签的旧需求工作簿")
	flag.StringVar(&after.Requirement, "after-prd", "", "带回归引用页签的新需求工作簿")
	table := flag.String("sheet", "", "配置页签名")
	lastColumn := flag.String("last-column", "", "参与比较的最后一列（范围从 A 开始）")
	flag.Parse()
	if flag.NArg() != 0 || before.Config == "" || after.Config == "" || before.Requirement == "" || after.Requirement == "" || *table == "" || *lastColumn == "" {
		flag.Usage()
		os.Exit(2)
	}
	report, err := requirementimpact.ReplayWorkbooks(before, after, *table, *lastColumn)
	if err == nil {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		err = enc.Encode(report)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
