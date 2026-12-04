-- SQLite's serialized timestamp values retain offsets; repository writes now
-- normalize to UTC. No table rebuild or speculative historic conversion.
SELECT 1;
