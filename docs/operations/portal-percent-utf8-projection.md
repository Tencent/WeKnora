# Invalid percent bytes in authorized Portal text

Exact main7ec's projection can reject valid UTF8 technical text when a literal
percent byte sequence (for example `%FF`) decodes to invalid UTF8 in its detection
view. D2 observed that fixed rejection category. This change addresses only that
projection failure; it does not change document/source authority or skip failed
resources. The real failing body is not stored in this document or test fixtures.

The complete original projection runs first. If it fails and the original input
is at most 64KiB, a pure helper repeats
the same entity/percent/format order for at most three passes with existing
source-span mappings. Only percent runs that decode to invalid UTF8 contribute
original source spans. At most 2048 runs/spans per pass/repair are inspected;
unknown mappings, larger failed input or overflow stay rejected. Normal text
above the repair budget retains the original 2MiB contract. Overlapping/adjacent original spans
are merged and replaced by `ENCODED-BYTE-OMITTED`. Other original bytes, including
ordinary valid technical percent literals, remain unchanged. The marker has no
whitespace or URL/path delimiters so a surrounding destination stays contiguous
for the original redactors rather than leaving a private query/path suffix.

Original invalid UTF8, the 2MiB limit, remaining percent/HTML decode depth and NUL
remain refusals. NUL coexisting in the same corrupted run also remains a refusal.
Only a demonstrably invalid decoded view with mapped invalid percent runs can be
repaired. The repaired string then runs through every original projection check
once, without recursive repair: strict images/locations/NUL and subsequent output
path checks remain. No unchecked output is returned. A query that would require
redaction is still rejected by `ValidatePortalQuery`.

Tests include mapped nested and HTML percent encodings, incomplete/overlong
UTF8, surrounding technical-byte fidelity, accepted UTF8 encodings, multiple
ranges, idempotence, unchanged original refusals, finite span budget and mixed
URL/path capabilities. In particular, a corrupted percent run inside an encoded
URL must not expose its following private query suffix. Synthetic strings do
not reconstruct the real failing document or prove real-call recovery.

Other D2 refusals were classified as NUL rather than decoded UTF8. Those remain
rejected; this patch does not claim to resolve every grep failure.

This local change has not been built, pushed, deployed or run against a provider
or database. Go tests are supplied for root-reviewed CI, including the existing
projection/technical/output/query fixtures. D2's repeated observation CPU is not
performance A/B evidence. Actual retained-call recovery requires root's reviewed
exact-head CI and controlled read-only replay before any production decision.
