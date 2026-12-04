# VLM default temperature precision

Upstream #5105 / `2e369ec4d4b8` fixes an avoidable wire-precision error:
`float64(float32(0.1))` serializes as `0.10000000149011612`. A strict provider can
reject that parameter before OCR/caption extraction. The default must serialize
as `0.1`. This issue was actually reproduced by the unchanged final upstream
HTTP request regression on frozen main
`a6ae1e145513c90669f47b237f3023e231f9ce6b`.

Reuse only the untyped `defaultTemp = 0.1` constant and its final regression;
do not replace upstream `remote_api.go`. Keep the local source-authorized Feishu
structured OCR, finite known-truncated retry, model spec/headers, admission and
task deadlines. Operator-provided temperatures remain in the same override
path. No new model calls, sources, migration, reparse or server changes.

Local before/after evidence is
`evidence/vlm-temperature-before-after.json`. The dedicated workflow requires the
actual named baseline failure and imprecise value, then the full VLM package
three times with race detection, including enterprise structured OCR, bounded
retry and deadline/cancellation tests. All HTTP calls are loopback fixtures;
no paid provider or enterprise business data is used.

This precision fix does not complete OCR editing/gallery/multimodal search,
nor prove live provider compatibility or business parsing quality. Cloud CI,
live OCR/Feishu/provider acceptance, test deployment and production remain
NOT_RUN until their separate evidence exists.
