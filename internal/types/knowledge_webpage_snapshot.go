package types

import "time"

// KnowledgeWebpageSnapshot holds the article captured by the URL reader before indexing.
type KnowledgeWebpageSnapshot struct {
	KnowledgeID string    `json:"-" gorm:"primaryKey"`
	SourceURL   string    `json:"-"`
	Attempt     int       `json:"-"`
	Markdown    string    `json:"markdown"`
	CapturedAt  time.Time `json:"captured_at"`
	Truncated   bool      `json:"truncated"`
}
