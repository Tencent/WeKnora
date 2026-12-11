//go:build anydoc && personal_exact_live

package service

import "testing"

func TestPersonalExactTextNativeAutomaticPublication(t *testing.T) {
	exerciseNativeResumeWithFormat(t, false, false,
		[]byte("Verified plain text import. Personal OAuth TXT content remains isolated and searchable.\n中文测试正文。"),
		nativeResumeFormatOptions{
			Format: "txt", UserOAuthImport: true, SummarySkipped: true,
			SkipAdditionalReadMatrix: true, ReturnAfterPublication: true,
		})
}
