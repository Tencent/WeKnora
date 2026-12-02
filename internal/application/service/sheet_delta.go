package service

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
)

type sheetUnit struct {
	Name    string
	Content string
	Hash    string
}

type sheetReusePlan struct {
	Reused  []string
	Changed []sheetUnit
	Removed []string
}

func sheetHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func planSheetReuse(previous, current []sheetUnit) sheetReusePlan {
	old := map[string]sheetUnit{}
	for _, sheet := range previous {
		old[sheet.Name] = sheet
	}
	seen := map[string]bool{}
	var plan sheetReusePlan
	for _, sheet := range current {
		if seen[sheet.Name] {
			continue
		}
		seen[sheet.Name] = true
		sheet.Hash = sheetHash(sheet.Content)
		if prior, ok := old[sheet.Name]; ok && prior.Hash == sheet.Hash {
			plan.Reused = append(plan.Reused, sheet.Name)
			continue
		}
		plan.Changed = append(plan.Changed, sheet)
	}
	for name := range old {
		if !seen[name] {
			plan.Removed = append(plan.Removed, name)
		}
	}
	sort.Strings(plan.Reused)
	sort.Strings(plan.Removed)
	return plan
}
