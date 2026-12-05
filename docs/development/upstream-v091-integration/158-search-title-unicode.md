# Preserve Unicode search-result titles

Upstream #4615 (`cb0e1bc1a940`) has an empty own diff; the operative UTF-8 boundary correction and tests arrived in precursor `6019fab4` / #4665. The complete chain is source-reviewed in batch155. This candidate narrowly adapts the title correction without importing web-discovery, provider or assistant features.

Frozen local `221065525c6b3f67de36816db59d1f97eaf30b7a` truncated DuckDuckGo titles at 100 bytes. Chinese titles below the intended character limit could be truncated early, and a truncation through a multibyte character produced invalid UTF-8 citation metadata. The candidate counts Unicode code points and appends the existing ellipsis only after 100 characters. Existing ASCII behavior, first-line selection, whitespace trimming and all provider/request/auth paths are retained. It does not promise grapheme-cluster segmentation.

The identical new Go contract reproduced four actual failures on the old source: Chinese below/at/above the limit and a supplementary-plane character crossing the byte boundary. Candidate full Web Search package tests passed with `-race -count=3`, including the new boundary cases. The first local build failed on the known MinGW stack-protector linker dependency; rerunning with the existing `CGO_LDFLAGS=-lssp` setting produced the recorded real baseline test failures. The build failure is preserved separately and is not counted as a reproduced behavioral failure.

See [scoped local evidence](evidence/search-title-unicode-local.json). Cloud CI is pending; test deployment, actual business retrieval A/B and production release are NOT_RUN. This fixes title fidelity, not ranking or answer accuracy, and no quality metric improvement is asserted.
