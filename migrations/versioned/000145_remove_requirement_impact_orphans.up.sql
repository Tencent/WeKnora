-- Migration: 000145_remove_requirement_impact_orphans
-- Description: The requirement-impact report and reference entry points were
--              removed in 36b79dff8. Their tables are no longer read or
--              written by any code path; drop them instead of keeping empty
--              orphan schema.

DROP TABLE IF EXISTS report_rows;
DROP TABLE IF EXISTS "references";
