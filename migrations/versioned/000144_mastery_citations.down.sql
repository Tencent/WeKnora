-- Migration 000144 down: drop the citation and like ledgers.

DROP TABLE IF EXISTS memory_answer_likes;
DROP TABLE IF EXISTS memory_citations;
DROP TABLE IF EXISTS memory_citation_events;
