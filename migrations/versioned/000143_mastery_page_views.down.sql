-- Migration 000143 down: drop the page-view ledgers.

DROP TABLE IF EXISTS memory_mastery_daily;
DROP TABLE IF EXISTS memory_page_views;
