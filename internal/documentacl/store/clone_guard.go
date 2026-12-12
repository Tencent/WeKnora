package store

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// ErrKnowledgeBaseCopyInProgress reports that a knowledge base copy currently prevents an ACL update.
var ErrKnowledgeBaseCopyInProgress = errors.New("knowledge base copy in progress")

// KnowledgeBaseCopyLockKey namespaces PostgreSQL advisory locks by resource.
func KnowledgeBaseCopyLockKey(tenant int64, kb string) string {
	return fmt.Sprintf("weknora/document-acl/knowledge-base-copy/%d/%s", tenant, kb)
}

func guardPolicyWriteDuringCopy(tx *gorm.DB, tenant int64, kb string) error {
	if kb == "" {
		return nil
	}
	var locked bool
	if err := tx.Raw("SELECT pg_try_advisory_xact_lock_shared(hashtextextended(?, 0))",
		KnowledgeBaseCopyLockKey(tenant, kb)).Scan(&locked).Error; err != nil {
		return err
	}
	if !locked {
		return ErrKnowledgeBaseCopyInProgress
	}
	return nil
}
