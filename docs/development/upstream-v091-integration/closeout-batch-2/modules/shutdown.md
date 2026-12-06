# shutdown

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 86. ec0ca46334556e5b49a981e9cf26189e162eca31 — PARTIAL

fix(server): run ResourceCleaner on signal shutdown instead of racing Fatalf exit (#3804)

Signal and desktop shutdown avoid manually closing the listener before Shutdown, wait for cleanup completion, split drain/cleanup contexts and continue hooks past deadline. Final process priority is BrowserSkill then FeishuSyncSafety before later hooks.

ResourceCleaner.Cleanup invokes no-argument functions serially and only logs ctx.Err after all hooks; cleanupStepTimeout is per hook and generic callbacks are unbounded. Therefore configured ShutdownTimeout is not a hard total bound even though documentation calls it a total budget. The original race is fixed, while bounded total lifecycle semantics need separate work; no shutdown test server/process was run.

Final source: `cmd/server/main.go`, `cmd/desktop/main.go`, `cmd/desktop/app.go`, `internal/container/cleanup.go`, `internal/container/container.go`, `internal/runtime/shutdown.go`.

Actual full diff: [86](../diffs/86-ec0ca46334556e5b49a981e9cf26189e162eca31.diff).
