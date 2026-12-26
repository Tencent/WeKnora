package types

import "unicode/utf8"

// MaxNameRunes matches the varchar(255) columns, which count characters rather than bytes.
const MaxNameRunes = 255

// MaxTagNameRunes matches knowledge_tags.name (varchar(128)), which counts
// characters rather than bytes.
const MaxTagNameRunes = 128

// MaxWikiFolderPathRunes matches wiki_folders.path (varchar(1024)). The
// materialized path concatenates every ancestor name, so it can overflow even
// when each individual folder name fits its own column.
const MaxWikiFolderPathRunes = 1024

// RunesOverLimit returns the rune count and whether it exceeds the given
// column limit. Postgres varchar(n) counts characters, not bytes.
func RunesOverLimit(value string, limit int) (int, bool) {
	n := utf8.RuneCountInString(value)
	return n, n > limit
}

// NameTooLong returns the rune count and whether it exceeds the name column limit.
func NameTooLong(value string) (int, bool) {
	return RunesOverLimit(value, MaxNameRunes)
}
