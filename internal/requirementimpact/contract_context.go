package requirementimpact

import "context"

type contractContextKey struct{}

type contractRevisionKey struct{}

// WithContract scopes one resolved export contract to a single sync run. The
// contract is fetched once per sync (see datasource.ContractSource) and must be
// visible to every workbook ingested during that same run, without a
// process-wide variable that concurrent syncs could race on.
func WithContract(ctx context.Context, contract ExportContract) context.Context {
	return context.WithValue(ctx, contractContextKey{}, contract)
}

// WithContractRevision records which revision the resolved contract came from
// (the repository commit SHA when it was fetched remotely). It is separate from
// ExportContract.Revision, which is a digest of the content: the SHA identifies
// the source version, the digest identifies the parsed declaration.
func WithContractRevision(ctx context.Context, revision string) context.Context {
	return context.WithValue(ctx, contractRevisionKey{}, revision)
}

// ContractRevisionFromContext returns the revision recorded for this sync run.
func ContractRevisionFromContext(ctx context.Context) (string, bool) {
	revision, ok := ctx.Value(contractRevisionKey{}).(string)
	return revision, ok && revision != ""
}

// ContractFromContext returns the contract resolved for this sync run.
func ContractFromContext(ctx context.Context) (ExportContract, bool) {
	contract, ok := ctx.Value(contractContextKey{}).(ExportContract)
	return contract, ok
}
