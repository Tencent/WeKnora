package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// rootSpan reads the attempt's root span: the status the UI's error banner and
// its progress bar are both driven by.
func rootSpan(t *testing.T, db *gorm.DB, knowledgeID string, attempt int) (status, code, message string) {
	t.Helper()
	require.NoError(t, db.Raw(
		`SELECT status, COALESCE(error_code, ''), COALESCE(error_message, '')
		   FROM knowledge_processing_spans
		  WHERE knowledge_id = ? AND attempt = ? AND kind = 'root'`,
		knowledgeID, attempt).Row().Scan(&status, &code, &message))
	return status, code, message
}
