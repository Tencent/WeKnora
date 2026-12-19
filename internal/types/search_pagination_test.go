package types

import (
	"math"
	"testing"
)

func TestPaginationOffsetDoesNotOverflow(t *testing.T) {
	cases := []struct {
		name     string
		page     int
		pageSize int
		expected int
	}{
		{name: "first page", page: 1, pageSize: 20, expected: 0},
		{name: "later page", page: 3, pageSize: 20, expected: 40},
		{name: "page size is capped", page: 2, pageSize: 5000, expected: 1000},
		{
			name:     "last addressable page",
			page:     math.MaxInt/1000 + 1,
			pageSize: 1000,
			expected: (math.MaxInt / 1000) * 1000,
		},
		{name: "page beyond the addressable range", page: math.MaxInt, pageSize: 1000, expected: math.MaxInt},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &Pagination{Page: tc.page, PageSize: tc.pageSize}
			if got := p.Offset(); got != tc.expected {
				t.Fatalf("Offset() = %d, want %d", got, tc.expected)
			}
			if got := p.Offset(); got < 0 {
				t.Fatalf("Offset() must never be negative, got %d", got)
			}
		})
	}
}
