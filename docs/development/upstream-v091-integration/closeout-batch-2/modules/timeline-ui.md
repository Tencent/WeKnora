# timeline-ui

Frozen source: `bb8431d9c906371b325e2e71038877036375663b`. Source review only; no tests/server/model/deployment.

Only the following listed commits are counted. Consult coverage.json for other commits in this functional chain; they remain pending unless separately reviewed.

## 43. a9c85fd17ed1f227b2fef7454e63408f05111963 — ALREADY_PRESENT

fix(frontend): keep pipeline offsets within chart bounds

Pipeline offset labels use --kp-offset-position, CSS clamp bounded by available width, ellipsis, and a title carrying the full duration.

Final template and kp-bar-offset stylesheet retain the change after later panel rework. This prevents visual overflow without changing processing durations, task state or authorization. Visual browser verification not run.

Final source: `frontend/src/components/knowledge-processing-timeline.vue`.

Actual full diff: [43](../diffs/43-a9c85fd17ed1f227b2fef7454e63408f05111963.diff).
