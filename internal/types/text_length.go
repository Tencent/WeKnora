package types

import "unicode/utf8"

// MaxNameRunes bounds user-supplied names and titles. The backing columns are
// varchar(255): a longer value used to reach PostgreSQL and come back to the
// caller as a 500 carrying the driver's "value too long for type character
// varying(255)". PostgreSQL counts characters, so the bound is runes - a
// 300-character Chinese title is over the limit while its 900 bytes are not
// what the column measures.
const MaxNameRunes = 255

// NameRuneCount returns the length of value in the unit MaxNameRunes uses.
func NameRuneCount(value string) int {
	return utf8.RuneCountInString(value)
}

// NameTooLong reports whether value exceeds MaxNameRunes and, when it does,
// how many characters it holds. Callers turn that into a 400 that names the
// field instead of letting the insert fail.
func NameTooLong(value string) (int, bool) {
	n := utf8.RuneCountInString(value)
	return n, n > MaxNameRunes
}
