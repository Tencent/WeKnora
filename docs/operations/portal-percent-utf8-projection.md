# Invalid percent bytes in authorized Portal text

Exact main7ec's projection can reject valid UTF8 technical text when a literal
percent byte sequence (for example `%FF`) decodes to invalid UTF8 in its detection
view, or decodes to NUL. D2 observed seven invalid-UTF8 and two NUL projection
refusals. This change addresses those mapped encoded-byte failures; it does not change document/source authority or skip failed
resources. The real failing body is not stored in this document or test fixtures.

The complete original projection runs first. If it fails and the original input
is at most 64KiB, a pure helper repeats
the same entity/percent/format order for at most three passes with existing
source-span mappings. Only percent runs that decode to invalid UTF8 or NUL contribute
original source spans. At most 2048 runs/spans per pass/repair are inspected;
unknown mappings, larger failed input or overflow stay rejected. Normal text
above the repair budget retains the original 2MiB contract. Overlapping/adjacent original spans
are merged and replaced by `ENCODED-BYTE-OMITTED`. Other original bytes, including
ordinary valid technical percent literals, remain unchanged. The marker has no
whitespace or URL/path delimiters so a surrounding destination stays contiguous
for the original redactors rather than leaving a private query/path suffix.

Original invalid UTF8, raw NUL, the 2MiB limit and remaining percent/HTML decode
depth remain refusals. An encoded NUL, including one coexisting with an invalid
UTF8 byte in the same percent run, is replaced by the inert marker. It is never
returned or ignored by the final predicate. Only a demonstrably invalid decoded
view with mapped offending percent runs can be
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

The original UTF8-only variant passed Linux full-package race checks and returned
evidence for original calls that previously failed. The encoded-NUL extension
also passed its native regression fixtures, including raw-NUL refusal, closed
image redaction and complete capability-suffix removal. Its full Linux and real
original-call verification are separate pending gates; the old variant's proof
is not evidence that this new revision has passed them.

No variant is merged, default-enabled in production or deployed. Go tests cover
the existing projection/technical/output/query fixtures. D2's repeated observation CPU is not
performance A/B evidence. Actual retained-call recovery requires root's reviewed
exact-head CI and controlled read-only replay before any production decision.
