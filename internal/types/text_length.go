package types

import "unicode/utf8"

// MaxNameRunes matches the varchar(255) columns, which count characters rather than bytes.
const MaxNameRunes = 255

// NameTooLong returns the rune count and whether it exceeds the name column limit.
func NameTooLong(value string) (int, bool) {
	n := utf8.RuneCountInString(value)
	return n, n > MaxNameRunes
}
