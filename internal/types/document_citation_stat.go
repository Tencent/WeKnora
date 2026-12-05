package types

// DocumentCitationStat counts distinct completed answers citing a current document.
type DocumentCitationStat struct {
	KnowledgeID    string `json:"knowledge_id"`
	KnowledgeTitle string `json:"knowledge_title"`
	CitedAnswers   int64  `json:"cited_answers"`
}
