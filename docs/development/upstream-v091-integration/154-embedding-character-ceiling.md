# Final embedding character ceiling

Frozen baseline: `b16513074f7569d29a4c69610c99b1e716589e41`.

The hybrid indexer previously truncated normalized inputs to 20,000 Unicode runes. A final technical identifier, field value or percentage could disappear while the original full text was stored for keyword retrieval. Different suffixes also shared the truncated provider-input digest.

The candidate refuses oversized vector inputs with a character-budget diagnostic before provider dispatch or repository writes in that indexing invocation. BatchIndex checks the complete supplied batch before its first 200-input provider window. Composite routing checks before any keyword/vector branch is launched. Keyword-only routing remains available for full text. Inline binary payload scrubbing remains unchanged; its explicit image placeholder counts toward the ceiling. Accepted inputs retain the same provider bytes and digest. This is a rune safety ceiling, not a model tokenizer or proof of token-budget fit.

The existing final-input preflight used by image updates now applies the same ceiling even when token_limit is zero or configured above it. It preserves the detached update candidate and original source/metadata rather than silently shortening required context.

## Validation

- Actual frozen local baseline: single overflow and a 201-item batch with overflow in its final item both FAIL the preservation contract and log truncation. Evidence is retained privately.
- Local complete retriever package: PASS; repeated race regression PASS before final formatting-only cleanup. Final applicable CI and exact same-probe baseline/candidate receipts are pending and must be read from the PR head.
- Contracts cover pre-dispatch and pre-save refusal, multi-engine fanout, exact 20,000-rune boundaries, CJK and supplementary Unicode, inline payload normalization, raw source preservation, keyword-only operation and accepted-input digest stability.
- Test environment: NOT_RUN for this candidate. Production: NOT_RUN. Real business A/B: NOT_RUN. No provider or business-database calls are part of these unit contracts.

## Boundaries and remaining work

This change does not make all document updates transactional. Some question, summary and edit callers persist content or delete previous vectors before reaching the indexer; they need their own final-input preflight and concurrent update fence. The image update path already has an earlier preflight, but post-admission storage failures are not an atomic DB/vector commit. Ordinary workers process multiple claimed windows: the whole supplied indexing batch is checked, not every future document window. Deterministic overflow retry classification is separate work. A completed generation result must be durably retained before adding a rejecting preflight after a paid question-generation call; the dedicated retained-result design remains unimplemented. Provider-specific token limits and configured truncation behavior remain separate from this character ceiling.

No data migration, bulk reparse, vector rebuild, model dispatch, permission change, production mutation or new test environment is required by this patch.
