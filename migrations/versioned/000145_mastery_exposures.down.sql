-- Migration 000145 down: drop the exposure log.

DROP INDEX IF EXISTS idx_mastery_exposure_candidate;
DROP INDEX IF EXISTS idx_mastery_exposure_scope;
DROP TABLE IF EXISTS memory_guide_exposures;
