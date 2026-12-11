package types

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// WikiSynonymGroup names one Wiki topic and the spellings that refer to it.
type WikiSynonymGroup struct {
	Canonical string   `json:"canonical" yaml:"canonical"`
	Aliases   []string `json:"aliases" yaml:"aliases"`
}

// WikiSynonymKey folds case and surrounding spaces for exact dictionary lookup.
func WikiSynonymKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// NormalizeWikiSynonyms validates and trims a proposed, complete dictionary.
func NormalizeWikiSynonyms(groups []WikiSynonymGroup) ([]WikiSynonymGroup, error) {
	clean := make([]WikiSynonymGroup, 0, len(groups))
	seen := make(map[string]struct{})
	for i, group := range groups {
		if len(group.Aliases) == 0 {
			return nil, fmt.Errorf("synonym group %d needs at least one alias", i+1)
		}
		names := append([]string{group.Canonical}, group.Aliases...)
		for j, name := range names {
			name = strings.TrimSpace(name)
			if name == "" || strings.ContainsAny(name, "\r\n") ||
				!utf8.ValidString(name) || utf8.RuneCountInString(name) > 512 {
				return nil, fmt.Errorf("synonym group %d needs names on a single line of 1–512 characters", i+1)
			}
			key := WikiSynonymKey(name)
			if _, duplicate := seen[key]; duplicate {
				return nil, fmt.Errorf("synonym name %q is already used", name)
			}
			seen[key] = struct{}{}
			names[j] = name
		}
		clean = append(clean, WikiSynonymGroup{Canonical: names[0], Aliases: names[1:]})
	}
	return clean, nil
}

// WikiSynonymGroupForTitle finds the group for either a canonical title or an alias.
func (c *WikiConfig) WikiSynonymGroupForTitle(title string) *WikiSynonymGroup {
	if c == nil || c.Synonyms == nil {
		return nil
	}
	key := WikiSynonymKey(title)
	for i := range *c.Synonyms {
		group := &(*c.Synonyms)[i]
		if WikiSynonymKey(group.Canonical) == key {
			return group
		}
		for _, alias := range group.Aliases {
			if WikiSynonymKey(alias) == key {
				return group
			}
		}
	}
	return nil
}

// WikiSynonymTitles compiles a dictionary for reuse within a Wiki ingest batch.
func (c *WikiConfig) WikiSynonymTitles() map[string]string {
	if c == nil || c.Synonyms == nil || len(*c.Synonyms) == 0 {
		return nil
	}
	titles := make(map[string]string)
	for _, group := range *c.Synonyms {
		titles[WikiSynonymKey(group.Canonical)] = group.Canonical
		for _, alias := range group.Aliases {
			titles[WikiSynonymKey(alias)] = group.Canonical
		}
	}
	return titles
}
