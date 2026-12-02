package types

import "time"

// EvaluationDatasetVersion stores immutable evaluation material independently
// from business knowledge bases. A version never overwrites another version.
type EvaluationDatasetVersion struct {
	TenantID      uint64    `gorm:"primaryKey;autoIncrement:false" json:"-"`
	DatasetID     string    `gorm:"primaryKey;size:64" json:"dataset_id"`
	Version       string    `gorm:"primaryKey;size:64" json:"version"`
	QuestionCount int       `json:"question_count"`
	PassageCount  int       `json:"passage_count"`
	Payload       JSON      `gorm:"type:jsonb" json:"-"`
	CreatedAt     time.Time `json:"created_at"`
}

// TableName selects the immutable dataset version table.
func (EvaluationDatasetVersion) TableName() string { return "evaluation_dataset_versions" }
