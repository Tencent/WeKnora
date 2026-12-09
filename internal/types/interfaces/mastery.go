package interfaces

// MasteryRepository is the storage contract for the knowledge-guidance ledgers.
// Like MemoryRepository, every method takes an explicit scope rather than
// reading it from ctx, and all rows are scoped by (tenant_id, subject_id).
//
// The contract is composed from one interface per capability rather than a
// single flat list: each slice of the feature only depends on the ledger it
// actually touches, and a reviewer can see that boundary in the type.
type MasteryRepository interface {
	MasteryPageViewRepository
	MasteryCitationRepository
}

// MasteryService computes the personal knowledge state from the ledgers and is
// the write/read API used by handlers and the graph endpoint.
type MasteryService interface {
	MasteryPageViewService
	MasteryCitationService
}
