# Final 55 upstream source conclusions

These 55 commits were the formal inventory's remaining PENDING rows at `a8d75dac`. Each original diff was read in full (`paths_read == paths_total` and the `--find-renames=0` path list). This directory records that source conclusion. It does not adopt behavior, run tests, or move the frozen production revision `fefa6157`.

| Decision | Count | Meaning |
|---|---:|---|
| ALREADY_PRESENT | 42 | The commit's behavior is already at local main. Later upstream follow-ups named in the review are not treated as gaps in that commit. |
| NOT_APPLICABLE | 7 | Not a porting candidate. Two early commits were reverted before both pins. Five plugin commits, including the 398-path removal `6c83d7ab`, are ancestors of both pins and their tree is absent at both pins. |
| ADAPT | 4 | Source gap stays on the development queue. Not implemented here. |
| PARTIAL | 1 | Only the UTF-8 shell truncation gap stays queued. Host approval and desktop sandbox stay out. |
| BETTER_LOCAL | 1 | Local README/product presentation stays. |

The five queued commits are `76a19f14c4ae` (workspace MCP selectors and ask errors), `5d3114fc9e57` (DingTalk scope and optional uploads), `3d81b977f12f` (ownership floor and citation handles), `92e7c0ab37bb` (retrieval budgets and embedding groups), and `d5cb842580d4` (shell-stream UTF-8). `development_queue_adopted` is false.

Volcengine knowledge rerank stays at local `WithMaxRetries(0)`. Upstream final still has `WithMaxRetries(1)`; that value is not ported back. Patches larger than 2.5 MiB keep a stat file and a sha256 instead of a second copy of the git object.
