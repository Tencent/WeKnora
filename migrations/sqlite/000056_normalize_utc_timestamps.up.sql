-- Canonicalize legacy SQLite timestamp strings (local offsets such as +08:00/-05:00,
-- ISO-8601 'T' separators, 'Z' suffixes, and trailing fractional zeros) into the exact
-- UTC layout written by go-sqlite3 ('YYYY-MM-DD HH:MM:SS[.<frac>]+00:00') while
-- preserving exact sub-second precision.
-- This ensures lexicographical comparisons (WHERE created_at > ?, ORDER BY updated_at)
-- against UTC query parameters remain consistent across pre-upgrade and post-upgrade rows.

-- messages
UPDATE messages
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE messages
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- knowledges
UPDATE knowledges
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE knowledges
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

UPDATE knowledges
SET processed_at = COALESCE(
    CASE
        WHEN processed_at LIKE '%Z' THEN
            CASE
                WHEN instr(processed_at, '.') > 0
                THEN datetime(substr(processed_at, 1, instr(processed_at, '.') - 1))
                     || rtrim(rtrim(substr(processed_at, instr(processed_at, '.'), length(processed_at) - instr(processed_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(processed_at) || '+00:00'
            END
        WHEN instr(processed_at, '.') > 0
        THEN datetime(substr(processed_at, 1, instr(processed_at, '.') - 1) || substr(processed_at, length(processed_at) - 5))
             || rtrim(rtrim(substr(processed_at, instr(processed_at, '.'), length(processed_at) - 5 - instr(processed_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(processed_at) || '+00:00'
    END,
    processed_at
)
WHERE typeof(processed_at) = 'text'
  AND (
    processed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR processed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    processed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      processed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(processed_at, 'T') = 0
    )
  );

-- knowledge_processing_spans
UPDATE knowledge_processing_spans
SET started_at = COALESCE(
    CASE
        WHEN started_at LIKE '%Z' THEN
            CASE
                WHEN instr(started_at, '.') > 0
                THEN datetime(substr(started_at, 1, instr(started_at, '.') - 1))
                     || rtrim(rtrim(substr(started_at, instr(started_at, '.'), length(started_at) - instr(started_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(started_at) || '+00:00'
            END
        WHEN instr(started_at, '.') > 0
        THEN datetime(substr(started_at, 1, instr(started_at, '.') - 1) || substr(started_at, length(started_at) - 5))
             || rtrim(rtrim(substr(started_at, instr(started_at, '.'), length(started_at) - 5 - instr(started_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(started_at) || '+00:00'
    END,
    started_at
)
WHERE typeof(started_at) = 'text'
  AND (
    started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(started_at, 'T') = 0
    )
  );

UPDATE knowledge_processing_spans
SET finished_at = COALESCE(
    CASE
        WHEN finished_at LIKE '%Z' THEN
            CASE
                WHEN instr(finished_at, '.') > 0
                THEN datetime(substr(finished_at, 1, instr(finished_at, '.') - 1))
                     || rtrim(rtrim(substr(finished_at, instr(finished_at, '.'), length(finished_at) - instr(finished_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(finished_at) || '+00:00'
            END
        WHEN instr(finished_at, '.') > 0
        THEN datetime(substr(finished_at, 1, instr(finished_at, '.') - 1) || substr(finished_at, length(finished_at) - 5))
             || rtrim(rtrim(substr(finished_at, instr(finished_at, '.'), length(finished_at) - 5 - instr(finished_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(finished_at) || '+00:00'
    END,
    finished_at
)
WHERE typeof(finished_at) = 'text'
  AND (
    finished_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR finished_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    finished_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      finished_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(finished_at, 'T') = 0
    )
  );

UPDATE knowledge_processing_spans
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE knowledge_processing_spans
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- wiki_pages
UPDATE wiki_pages
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE wiki_pages
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- task_pending_ops
UPDATE task_pending_ops
SET enqueued_at = COALESCE(
    CASE
        WHEN enqueued_at LIKE '%Z' THEN
            CASE
                WHEN instr(enqueued_at, '.') > 0
                THEN datetime(substr(enqueued_at, 1, instr(enqueued_at, '.') - 1))
                     || rtrim(rtrim(substr(enqueued_at, instr(enqueued_at, '.'), length(enqueued_at) - instr(enqueued_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(enqueued_at) || '+00:00'
            END
        WHEN instr(enqueued_at, '.') > 0
        THEN datetime(substr(enqueued_at, 1, instr(enqueued_at, '.') - 1) || substr(enqueued_at, length(enqueued_at) - 5))
             || rtrim(rtrim(substr(enqueued_at, instr(enqueued_at, '.'), length(enqueued_at) - 5 - instr(enqueued_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(enqueued_at) || '+00:00'
    END,
    enqueued_at
)
WHERE typeof(enqueued_at) = 'text'
  AND (
    enqueued_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR enqueued_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    enqueued_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      enqueued_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(enqueued_at, 'T') = 0
    )
  );

UPDATE task_pending_ops
SET claimed_at = COALESCE(
    CASE
        WHEN claimed_at LIKE '%Z' THEN
            CASE
                WHEN instr(claimed_at, '.') > 0
                THEN datetime(substr(claimed_at, 1, instr(claimed_at, '.') - 1))
                     || rtrim(rtrim(substr(claimed_at, instr(claimed_at, '.'), length(claimed_at) - instr(claimed_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(claimed_at) || '+00:00'
            END
        WHEN instr(claimed_at, '.') > 0
        THEN datetime(substr(claimed_at, 1, instr(claimed_at, '.') - 1) || substr(claimed_at, length(claimed_at) - 5))
             || rtrim(rtrim(substr(claimed_at, instr(claimed_at, '.'), length(claimed_at) - 5 - instr(claimed_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(claimed_at) || '+00:00'
    END,
    claimed_at
)
WHERE typeof(claimed_at) = 'text'
  AND (
    claimed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR claimed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    claimed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      claimed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(claimed_at, 'T') = 0
    )
  );

-- task_dead_letters
UPDATE task_dead_letters
SET failed_at = COALESCE(
    CASE
        WHEN failed_at LIKE '%Z' THEN
            CASE
                WHEN instr(failed_at, '.') > 0
                THEN datetime(substr(failed_at, 1, instr(failed_at, '.') - 1))
                     || rtrim(rtrim(substr(failed_at, instr(failed_at, '.'), length(failed_at) - instr(failed_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(failed_at) || '+00:00'
            END
        WHEN instr(failed_at, '.') > 0
        THEN datetime(substr(failed_at, 1, instr(failed_at, '.') - 1) || substr(failed_at, length(failed_at) - 5))
             || rtrim(rtrim(substr(failed_at, instr(failed_at, '.'), length(failed_at) - 5 - instr(failed_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(failed_at) || '+00:00'
    END,
    failed_at
)
WHERE typeof(failed_at) = 'text'
  AND (
    failed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR failed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    failed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      failed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(failed_at, 'T') = 0
    )
  );

-- agent_prompts
UPDATE agent_prompts
SET lease_until = COALESCE(
    CASE
        WHEN lease_until LIKE '%Z' THEN
            CASE
                WHEN instr(lease_until, '.') > 0
                THEN datetime(substr(lease_until, 1, instr(lease_until, '.') - 1))
                     || rtrim(rtrim(substr(lease_until, instr(lease_until, '.'), length(lease_until) - instr(lease_until, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(lease_until) || '+00:00'
            END
        WHEN instr(lease_until, '.') > 0
        THEN datetime(substr(lease_until, 1, instr(lease_until, '.') - 1) || substr(lease_until, length(lease_until) - 5))
             || rtrim(rtrim(substr(lease_until, instr(lease_until, '.'), length(lease_until) - 5 - instr(lease_until, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(lease_until) || '+00:00'
    END,
    lease_until
)
WHERE typeof(lease_until) = 'text'
  AND (
    lease_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR lease_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    lease_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      lease_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(lease_until, 'T') = 0
    )
  );

UPDATE agent_prompts
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE agent_prompts
SET resolved_at = COALESCE(
    CASE
        WHEN resolved_at LIKE '%Z' THEN
            CASE
                WHEN instr(resolved_at, '.') > 0
                THEN datetime(substr(resolved_at, 1, instr(resolved_at, '.') - 1))
                     || rtrim(rtrim(substr(resolved_at, instr(resolved_at, '.'), length(resolved_at) - instr(resolved_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(resolved_at) || '+00:00'
            END
        WHEN instr(resolved_at, '.') > 0
        THEN datetime(substr(resolved_at, 1, instr(resolved_at, '.') - 1) || substr(resolved_at, length(resolved_at) - 5))
             || rtrim(rtrim(substr(resolved_at, instr(resolved_at, '.'), length(resolved_at) - 5 - instr(resolved_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(resolved_at) || '+00:00'
    END,
    resolved_at
)
WHERE typeof(resolved_at) = 'text'
  AND (
    resolved_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR resolved_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    resolved_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      resolved_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(resolved_at, 'T') = 0
    )
  );

UPDATE agent_prompts
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE agent_prompts
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- mcp_oauth_tokens
UPDATE mcp_oauth_tokens
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE mcp_oauth_tokens
SET refresh_lease_until = COALESCE(
    CASE
        WHEN refresh_lease_until LIKE '%Z' THEN
            CASE
                WHEN instr(refresh_lease_until, '.') > 0
                THEN datetime(substr(refresh_lease_until, 1, instr(refresh_lease_until, '.') - 1))
                     || rtrim(rtrim(substr(refresh_lease_until, instr(refresh_lease_until, '.'), length(refresh_lease_until) - instr(refresh_lease_until, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(refresh_lease_until) || '+00:00'
            END
        WHEN instr(refresh_lease_until, '.') > 0
        THEN datetime(substr(refresh_lease_until, 1, instr(refresh_lease_until, '.') - 1) || substr(refresh_lease_until, length(refresh_lease_until) - 5))
             || rtrim(rtrim(substr(refresh_lease_until, instr(refresh_lease_until, '.'), length(refresh_lease_until) - 5 - instr(refresh_lease_until, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(refresh_lease_until) || '+00:00'
    END,
    refresh_lease_until
)
WHERE typeof(refresh_lease_until) = 'text'
  AND (
    refresh_lease_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR refresh_lease_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    refresh_lease_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      refresh_lease_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(refresh_lease_until, 'T') = 0
    )
  );

UPDATE mcp_oauth_tokens
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE mcp_oauth_tokens
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- auth_tokens
UPDATE auth_tokens
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE auth_tokens
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE auth_tokens
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- memory_items
UPDATE memory_items
SET valid_from = COALESCE(
    CASE
        WHEN valid_from LIKE '%Z' THEN
            CASE
                WHEN instr(valid_from, '.') > 0
                THEN datetime(substr(valid_from, 1, instr(valid_from, '.') - 1))
                     || rtrim(rtrim(substr(valid_from, instr(valid_from, '.'), length(valid_from) - instr(valid_from, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(valid_from) || '+00:00'
            END
        WHEN instr(valid_from, '.') > 0
        THEN datetime(substr(valid_from, 1, instr(valid_from, '.') - 1) || substr(valid_from, length(valid_from) - 5))
             || rtrim(rtrim(substr(valid_from, instr(valid_from, '.'), length(valid_from) - 5 - instr(valid_from, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(valid_from) || '+00:00'
    END,
    valid_from
)
WHERE typeof(valid_from) = 'text'
  AND (
    valid_from GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR valid_from GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    valid_from GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      valid_from GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(valid_from, 'T') = 0
    )
  );

UPDATE memory_items
SET invalid_at = COALESCE(
    CASE
        WHEN invalid_at LIKE '%Z' THEN
            CASE
                WHEN instr(invalid_at, '.') > 0
                THEN datetime(substr(invalid_at, 1, instr(invalid_at, '.') - 1))
                     || rtrim(rtrim(substr(invalid_at, instr(invalid_at, '.'), length(invalid_at) - instr(invalid_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(invalid_at) || '+00:00'
            END
        WHEN instr(invalid_at, '.') > 0
        THEN datetime(substr(invalid_at, 1, instr(invalid_at, '.') - 1) || substr(invalid_at, length(invalid_at) - 5))
             || rtrim(rtrim(substr(invalid_at, instr(invalid_at, '.'), length(invalid_at) - 5 - instr(invalid_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(invalid_at) || '+00:00'
    END,
    invalid_at
)
WHERE typeof(invalid_at) = 'text'
  AND (
    invalid_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR invalid_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    invalid_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      invalid_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(invalid_at, 'T') = 0
    )
  );

UPDATE memory_items
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE memory_items
SET last_used_at = COALESCE(
    CASE
        WHEN last_used_at LIKE '%Z' THEN
            CASE
                WHEN instr(last_used_at, '.') > 0
                THEN datetime(substr(last_used_at, 1, instr(last_used_at, '.') - 1))
                     || rtrim(rtrim(substr(last_used_at, instr(last_used_at, '.'), length(last_used_at) - instr(last_used_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(last_used_at) || '+00:00'
            END
        WHEN instr(last_used_at, '.') > 0
        THEN datetime(substr(last_used_at, 1, instr(last_used_at, '.') - 1) || substr(last_used_at, length(last_used_at) - 5))
             || rtrim(rtrim(substr(last_used_at, instr(last_used_at, '.'), length(last_used_at) - 5 - instr(last_used_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(last_used_at) || '+00:00'
    END,
    last_used_at
)
WHERE typeof(last_used_at) = 'text'
  AND (
    last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(last_used_at, 'T') = 0
    )
  );

UPDATE memory_items
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE memory_items
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- memory_extraction_sessions
UPDATE memory_extraction_sessions
SET cursor_at = COALESCE(
    CASE
        WHEN cursor_at LIKE '%Z' THEN
            CASE
                WHEN instr(cursor_at, '.') > 0
                THEN datetime(substr(cursor_at, 1, instr(cursor_at, '.') - 1))
                     || rtrim(rtrim(substr(cursor_at, instr(cursor_at, '.'), length(cursor_at) - instr(cursor_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(cursor_at) || '+00:00'
            END
        WHEN instr(cursor_at, '.') > 0
        THEN datetime(substr(cursor_at, 1, instr(cursor_at, '.') - 1) || substr(cursor_at, length(cursor_at) - 5))
             || rtrim(rtrim(substr(cursor_at, instr(cursor_at, '.'), length(cursor_at) - 5 - instr(cursor_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(cursor_at) || '+00:00'
    END,
    cursor_at
)
WHERE typeof(cursor_at) = 'text'
  AND (
    cursor_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR cursor_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    cursor_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      cursor_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(cursor_at, 'T') = 0
    )
  );

UPDATE memory_extraction_sessions
SET failed_from_at = COALESCE(
    CASE
        WHEN failed_from_at LIKE '%Z' THEN
            CASE
                WHEN instr(failed_from_at, '.') > 0
                THEN datetime(substr(failed_from_at, 1, instr(failed_from_at, '.') - 1))
                     || rtrim(rtrim(substr(failed_from_at, instr(failed_from_at, '.'), length(failed_from_at) - instr(failed_from_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(failed_from_at) || '+00:00'
            END
        WHEN instr(failed_from_at, '.') > 0
        THEN datetime(substr(failed_from_at, 1, instr(failed_from_at, '.') - 1) || substr(failed_from_at, length(failed_from_at) - 5))
             || rtrim(rtrim(substr(failed_from_at, instr(failed_from_at, '.'), length(failed_from_at) - 5 - instr(failed_from_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(failed_from_at) || '+00:00'
    END,
    failed_from_at
)
WHERE typeof(failed_from_at) = 'text'
  AND (
    failed_from_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR failed_from_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    failed_from_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      failed_from_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(failed_from_at, 'T') = 0
    )
  );

UPDATE memory_extraction_sessions
SET failed_to_at = COALESCE(
    CASE
        WHEN failed_to_at LIKE '%Z' THEN
            CASE
                WHEN instr(failed_to_at, '.') > 0
                THEN datetime(substr(failed_to_at, 1, instr(failed_to_at, '.') - 1))
                     || rtrim(rtrim(substr(failed_to_at, instr(failed_to_at, '.'), length(failed_to_at) - instr(failed_to_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(failed_to_at) || '+00:00'
            END
        WHEN instr(failed_to_at, '.') > 0
        THEN datetime(substr(failed_to_at, 1, instr(failed_to_at, '.') - 1) || substr(failed_to_at, length(failed_to_at) - 5))
             || rtrim(rtrim(substr(failed_to_at, instr(failed_to_at, '.'), length(failed_to_at) - 5 - instr(failed_to_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(failed_to_at) || '+00:00'
    END,
    failed_to_at
)
WHERE typeof(failed_to_at) = 'text'
  AND (
    failed_to_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR failed_to_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    failed_to_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      failed_to_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(failed_to_at, 'T') = 0
    )
  );

UPDATE memory_extraction_sessions
SET failed_at = COALESCE(
    CASE
        WHEN failed_at LIKE '%Z' THEN
            CASE
                WHEN instr(failed_at, '.') > 0
                THEN datetime(substr(failed_at, 1, instr(failed_at, '.') - 1))
                     || rtrim(rtrim(substr(failed_at, instr(failed_at, '.'), length(failed_at) - instr(failed_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(failed_at) || '+00:00'
            END
        WHEN instr(failed_at, '.') > 0
        THEN datetime(substr(failed_at, 1, instr(failed_at, '.') - 1) || substr(failed_at, length(failed_at) - 5))
             || rtrim(rtrim(substr(failed_at, instr(failed_at, '.'), length(failed_at) - 5 - instr(failed_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(failed_at) || '+00:00'
    END,
    failed_at
)
WHERE typeof(failed_at) = 'text'
  AND (
    failed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR failed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    failed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      failed_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(failed_at, 'T') = 0
    )
  );

UPDATE memory_extraction_sessions
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- memory_tombstones
UPDATE memory_tombstones
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

-- session_sandbox_assignments
UPDATE session_sandbox_assignments
SET released_at = COALESCE(
    CASE
        WHEN released_at LIKE '%Z' THEN
            CASE
                WHEN instr(released_at, '.') > 0
                THEN datetime(substr(released_at, 1, instr(released_at, '.') - 1))
                     || rtrim(rtrim(substr(released_at, instr(released_at, '.'), length(released_at) - instr(released_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(released_at) || '+00:00'
            END
        WHEN instr(released_at, '.') > 0
        THEN datetime(substr(released_at, 1, instr(released_at, '.') - 1) || substr(released_at, length(released_at) - 5))
             || rtrim(rtrim(substr(released_at, instr(released_at, '.'), length(released_at) - 5 - instr(released_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(released_at) || '+00:00'
    END,
    released_at
)
WHERE typeof(released_at) = 'text'
  AND (
    released_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR released_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    released_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      released_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(released_at, 'T') = 0
    )
  );

UPDATE session_sandbox_assignments
SET cleanup_due_at = COALESCE(
    CASE
        WHEN cleanup_due_at LIKE '%Z' THEN
            CASE
                WHEN instr(cleanup_due_at, '.') > 0
                THEN datetime(substr(cleanup_due_at, 1, instr(cleanup_due_at, '.') - 1))
                     || rtrim(rtrim(substr(cleanup_due_at, instr(cleanup_due_at, '.'), length(cleanup_due_at) - instr(cleanup_due_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(cleanup_due_at) || '+00:00'
            END
        WHEN instr(cleanup_due_at, '.') > 0
        THEN datetime(substr(cleanup_due_at, 1, instr(cleanup_due_at, '.') - 1) || substr(cleanup_due_at, length(cleanup_due_at) - 5))
             || rtrim(rtrim(substr(cleanup_due_at, instr(cleanup_due_at, '.'), length(cleanup_due_at) - 5 - instr(cleanup_due_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(cleanup_due_at) || '+00:00'
    END,
    cleanup_due_at
)
WHERE typeof(cleanup_due_at) = 'text'
  AND (
    cleanup_due_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR cleanup_due_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    cleanup_due_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      cleanup_due_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(cleanup_due_at, 'T') = 0
    )
  );

-- sandbox_user_machines
UPDATE sandbox_user_machines
SET empty_since = COALESCE(
    CASE
        WHEN empty_since LIKE '%Z' THEN
            CASE
                WHEN instr(empty_since, '.') > 0
                THEN datetime(substr(empty_since, 1, instr(empty_since, '.') - 1))
                     || rtrim(rtrim(substr(empty_since, instr(empty_since, '.'), length(empty_since) - instr(empty_since, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(empty_since) || '+00:00'
            END
        WHEN instr(empty_since, '.') > 0
        THEN datetime(substr(empty_since, 1, instr(empty_since, '.') - 1) || substr(empty_since, length(empty_since) - 5))
             || rtrim(rtrim(substr(empty_since, instr(empty_since, '.'), length(empty_since) - 5 - instr(empty_since, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(empty_since) || '+00:00'
    END,
    empty_since
)
WHERE typeof(empty_since) = 'text'
  AND (
    empty_since GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR empty_since GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    empty_since GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      empty_since GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(empty_since, 'T') = 0
    )
  );

-- temporary_documents
UPDATE temporary_documents
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE temporary_documents
SET started_at = COALESCE(
    CASE
        WHEN started_at LIKE '%Z' THEN
            CASE
                WHEN instr(started_at, '.') > 0
                THEN datetime(substr(started_at, 1, instr(started_at, '.') - 1))
                     || rtrim(rtrim(substr(started_at, instr(started_at, '.'), length(started_at) - instr(started_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(started_at) || '+00:00'
            END
        WHEN instr(started_at, '.') > 0
        THEN datetime(substr(started_at, 1, instr(started_at, '.') - 1) || substr(started_at, length(started_at) - 5))
             || rtrim(rtrim(substr(started_at, instr(started_at, '.'), length(started_at) - 5 - instr(started_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(started_at) || '+00:00'
    END,
    started_at
)
WHERE typeof(started_at) = 'text'
  AND (
    started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(started_at, 'T') = 0
    )
  );

UPDATE temporary_documents
SET ready_at = COALESCE(
    CASE
        WHEN ready_at LIKE '%Z' THEN
            CASE
                WHEN instr(ready_at, '.') > 0
                THEN datetime(substr(ready_at, 1, instr(ready_at, '.') - 1))
                     || rtrim(rtrim(substr(ready_at, instr(ready_at, '.'), length(ready_at) - instr(ready_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(ready_at) || '+00:00'
            END
        WHEN instr(ready_at, '.') > 0
        THEN datetime(substr(ready_at, 1, instr(ready_at, '.') - 1) || substr(ready_at, length(ready_at) - 5))
             || rtrim(rtrim(substr(ready_at, instr(ready_at, '.'), length(ready_at) - 5 - instr(ready_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(ready_at) || '+00:00'
    END,
    ready_at
)
WHERE typeof(ready_at) = 'text'
  AND (
    ready_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR ready_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    ready_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      ready_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(ready_at, 'T') = 0
    )
  );

UPDATE temporary_documents
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE temporary_documents
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- notifications
UPDATE notifications
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE notifications
SET read_at = COALESCE(
    CASE
        WHEN read_at LIKE '%Z' THEN
            CASE
                WHEN instr(read_at, '.') > 0
                THEN datetime(substr(read_at, 1, instr(read_at, '.') - 1))
                     || rtrim(rtrim(substr(read_at, instr(read_at, '.'), length(read_at) - instr(read_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(read_at) || '+00:00'
            END
        WHEN instr(read_at, '.') > 0
        THEN datetime(substr(read_at, 1, instr(read_at, '.') - 1) || substr(read_at, length(read_at) - 5))
             || rtrim(rtrim(substr(read_at, instr(read_at, '.'), length(read_at) - 5 - instr(read_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(read_at) || '+00:00'
    END,
    read_at
)
WHERE typeof(read_at) = 'text'
  AND (
    read_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR read_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    read_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      read_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(read_at, 'T') = 0
    )
  );

-- sync_logs
UPDATE sync_logs
SET started_at = COALESCE(
    CASE
        WHEN started_at LIKE '%Z' THEN
            CASE
                WHEN instr(started_at, '.') > 0
                THEN datetime(substr(started_at, 1, instr(started_at, '.') - 1))
                     || rtrim(rtrim(substr(started_at, instr(started_at, '.'), length(started_at) - instr(started_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(started_at) || '+00:00'
            END
        WHEN instr(started_at, '.') > 0
        THEN datetime(substr(started_at, 1, instr(started_at, '.') - 1) || substr(started_at, length(started_at) - 5))
             || rtrim(rtrim(substr(started_at, instr(started_at, '.'), length(started_at) - 5 - instr(started_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(started_at) || '+00:00'
    END,
    started_at
)
WHERE typeof(started_at) = 'text'
  AND (
    started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      started_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(started_at, 'T') = 0
    )
  );

UPDATE sync_logs
SET finished_at = COALESCE(
    CASE
        WHEN finished_at LIKE '%Z' THEN
            CASE
                WHEN instr(finished_at, '.') > 0
                THEN datetime(substr(finished_at, 1, instr(finished_at, '.') - 1))
                     || rtrim(rtrim(substr(finished_at, instr(finished_at, '.'), length(finished_at) - instr(finished_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(finished_at) || '+00:00'
            END
        WHEN instr(finished_at, '.') > 0
        THEN datetime(substr(finished_at, 1, instr(finished_at, '.') - 1) || substr(finished_at, length(finished_at) - 5))
             || rtrim(rtrim(substr(finished_at, instr(finished_at, '.'), length(finished_at) - 5 - instr(finished_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(finished_at) || '+00:00'
    END,
    finished_at
)
WHERE typeof(finished_at) = 'text'
  AND (
    finished_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR finished_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    finished_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      finished_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(finished_at, 'T') = 0
    )
  );

UPDATE sync_logs
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE sync_logs
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- data_sources
UPDATE data_sources
SET last_sync_at = COALESCE(
    CASE
        WHEN last_sync_at LIKE '%Z' THEN
            CASE
                WHEN instr(last_sync_at, '.') > 0
                THEN datetime(substr(last_sync_at, 1, instr(last_sync_at, '.') - 1))
                     || rtrim(rtrim(substr(last_sync_at, instr(last_sync_at, '.'), length(last_sync_at) - instr(last_sync_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(last_sync_at) || '+00:00'
            END
        WHEN instr(last_sync_at, '.') > 0
        THEN datetime(substr(last_sync_at, 1, instr(last_sync_at, '.') - 1) || substr(last_sync_at, length(last_sync_at) - 5))
             || rtrim(rtrim(substr(last_sync_at, instr(last_sync_at, '.'), length(last_sync_at) - 5 - instr(last_sync_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(last_sync_at) || '+00:00'
    END,
    last_sync_at
)
WHERE typeof(last_sync_at) = 'text'
  AND (
    last_sync_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR last_sync_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    last_sync_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      last_sync_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(last_sync_at, 'T') = 0
    )
  );

UPDATE data_sources
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE data_sources
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- audit_logs
UPDATE audit_logs
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

-- tenant_invitations
UPDATE tenant_invitations
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE tenant_invitations
SET responded_at = COALESCE(
    CASE
        WHEN responded_at LIKE '%Z' THEN
            CASE
                WHEN instr(responded_at, '.') > 0
                THEN datetime(substr(responded_at, 1, instr(responded_at, '.') - 1))
                     || rtrim(rtrim(substr(responded_at, instr(responded_at, '.'), length(responded_at) - instr(responded_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(responded_at) || '+00:00'
            END
        WHEN instr(responded_at, '.') > 0
        THEN datetime(substr(responded_at, 1, instr(responded_at, '.') - 1) || substr(responded_at, length(responded_at) - 5))
             || rtrim(rtrim(substr(responded_at, instr(responded_at, '.'), length(responded_at) - 5 - instr(responded_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(responded_at) || '+00:00'
    END,
    responded_at
)
WHERE typeof(responded_at) = 'text'
  AND (
    responded_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR responded_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    responded_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      responded_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(responded_at, 'T') = 0
    )
  );

UPDATE tenant_invitations
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE tenant_invitations
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- tenant_skills
UPDATE tenant_skills
SET installing_since = COALESCE(
    CASE
        WHEN installing_since LIKE '%Z' THEN
            CASE
                WHEN instr(installing_since, '.') > 0
                THEN datetime(substr(installing_since, 1, instr(installing_since, '.') - 1))
                     || rtrim(rtrim(substr(installing_since, instr(installing_since, '.'), length(installing_since) - instr(installing_since, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(installing_since) || '+00:00'
            END
        WHEN instr(installing_since, '.') > 0
        THEN datetime(substr(installing_since, 1, instr(installing_since, '.') - 1) || substr(installing_since, length(installing_since) - 5))
             || rtrim(rtrim(substr(installing_since, instr(installing_since, '.'), length(installing_since) - 5 - instr(installing_since, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(installing_since) || '+00:00'
    END,
    installing_since
)
WHERE typeof(installing_since) = 'text'
  AND (
    installing_since GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR installing_since GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    installing_since GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      installing_since GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(installing_since, 'T') = 0
    )
  );

UPDATE tenant_skills
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE tenant_skills
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- resource_access_grants
UPDATE resource_access_grants
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE resource_access_grants
SET revoked_at = COALESCE(
    CASE
        WHEN revoked_at LIKE '%Z' THEN
            CASE
                WHEN instr(revoked_at, '.') > 0
                THEN datetime(substr(revoked_at, 1, instr(revoked_at, '.') - 1))
                     || rtrim(rtrim(substr(revoked_at, instr(revoked_at, '.'), length(revoked_at) - instr(revoked_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(revoked_at) || '+00:00'
            END
        WHEN instr(revoked_at, '.') > 0
        THEN datetime(substr(revoked_at, 1, instr(revoked_at, '.') - 1) || substr(revoked_at, length(revoked_at) - 5))
             || rtrim(rtrim(substr(revoked_at, instr(revoked_at, '.'), length(revoked_at) - 5 - instr(revoked_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(revoked_at) || '+00:00'
    END,
    revoked_at
)
WHERE typeof(revoked_at) = 'text'
  AND (
    revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(revoked_at, 'T') = 0
    )
  );

UPDATE resource_access_grants
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

-- resources
UPDATE resources
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE resources
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE resources
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- fork_snapshot_leases
UPDATE fork_snapshot_leases
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

-- sessions
UPDATE sessions
SET pinned_at = COALESCE(
    CASE
        WHEN pinned_at LIKE '%Z' THEN
            CASE
                WHEN instr(pinned_at, '.') > 0
                THEN datetime(substr(pinned_at, 1, instr(pinned_at, '.') - 1))
                     || rtrim(rtrim(substr(pinned_at, instr(pinned_at, '.'), length(pinned_at) - instr(pinned_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(pinned_at) || '+00:00'
            END
        WHEN instr(pinned_at, '.') > 0
        THEN datetime(substr(pinned_at, 1, instr(pinned_at, '.') - 1) || substr(pinned_at, length(pinned_at) - 5))
             || rtrim(rtrim(substr(pinned_at, instr(pinned_at, '.'), length(pinned_at) - 5 - instr(pinned_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(pinned_at) || '+00:00'
    END,
    pinned_at
)
WHERE typeof(pinned_at) = 'text'
  AND (
    pinned_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR pinned_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    pinned_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      pinned_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(pinned_at, 'T') = 0
    )
  );

UPDATE sessions
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE sessions
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- agent_grants
UPDATE agent_grants
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE agent_grants
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

UPDATE agent_grants
SET last_used_at = COALESCE(
    CASE
        WHEN last_used_at LIKE '%Z' THEN
            CASE
                WHEN instr(last_used_at, '.') > 0
                THEN datetime(substr(last_used_at, 1, instr(last_used_at, '.') - 1))
                     || rtrim(rtrim(substr(last_used_at, instr(last_used_at, '.'), length(last_used_at) - instr(last_used_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(last_used_at) || '+00:00'
            END
        WHEN instr(last_used_at, '.') > 0
        THEN datetime(substr(last_used_at, 1, instr(last_used_at, '.') - 1) || substr(last_used_at, length(last_used_at) - 5))
             || rtrim(rtrim(substr(last_used_at, instr(last_used_at, '.'), length(last_used_at) - 5 - instr(last_used_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(last_used_at) || '+00:00'
    END,
    last_used_at
)
WHERE typeof(last_used_at) = 'text'
  AND (
    last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(last_used_at, 'T') = 0
    )
  );

UPDATE agent_grants
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE agent_grants
SET revoked_at = COALESCE(
    CASE
        WHEN revoked_at LIKE '%Z' THEN
            CASE
                WHEN instr(revoked_at, '.') > 0
                THEN datetime(substr(revoked_at, 1, instr(revoked_at, '.') - 1))
                     || rtrim(rtrim(substr(revoked_at, instr(revoked_at, '.'), length(revoked_at) - instr(revoked_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(revoked_at) || '+00:00'
            END
        WHEN instr(revoked_at, '.') > 0
        THEN datetime(substr(revoked_at, 1, instr(revoked_at, '.') - 1) || substr(revoked_at, length(revoked_at) - 5))
             || rtrim(rtrim(substr(revoked_at, instr(revoked_at, '.'), length(revoked_at) - 5 - instr(revoked_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(revoked_at) || '+00:00'
    END,
    revoked_at
)
WHERE typeof(revoked_at) = 'text'
  AND (
    revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(revoked_at, 'T') = 0
    )
  );

-- tenant_api_keys
UPDATE tenant_api_keys
SET last_used_at = COALESCE(
    CASE
        WHEN last_used_at LIKE '%Z' THEN
            CASE
                WHEN instr(last_used_at, '.') > 0
                THEN datetime(substr(last_used_at, 1, instr(last_used_at, '.') - 1))
                     || rtrim(rtrim(substr(last_used_at, instr(last_used_at, '.'), length(last_used_at) - instr(last_used_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(last_used_at) || '+00:00'
            END
        WHEN instr(last_used_at, '.') > 0
        THEN datetime(substr(last_used_at, 1, instr(last_used_at, '.') - 1) || substr(last_used_at, length(last_used_at) - 5))
             || rtrim(rtrim(substr(last_used_at, instr(last_used_at, '.'), length(last_used_at) - 5 - instr(last_used_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(last_used_at) || '+00:00'
    END,
    last_used_at
)
WHERE typeof(last_used_at) = 'text'
  AND (
    last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(last_used_at, 'T') = 0
    )
  );

UPDATE tenant_api_keys
SET expires_at = COALESCE(
    CASE
        WHEN expires_at LIKE '%Z' THEN
            CASE
                WHEN instr(expires_at, '.') > 0
                THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1))
                     || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - instr(expires_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(expires_at) || '+00:00'
            END
        WHEN instr(expires_at, '.') > 0
        THEN datetime(substr(expires_at, 1, instr(expires_at, '.') - 1) || substr(expires_at, length(expires_at) - 5))
             || rtrim(rtrim(substr(expires_at, instr(expires_at, '.'), length(expires_at) - 5 - instr(expires_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(expires_at) || '+00:00'
    END,
    expires_at
)
WHERE typeof(expires_at) = 'text'
  AND (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(expires_at, 'T') = 0
    )
  );

UPDATE tenant_api_keys
SET revoked_at = COALESCE(
    CASE
        WHEN revoked_at LIKE '%Z' THEN
            CASE
                WHEN instr(revoked_at, '.') > 0
                THEN datetime(substr(revoked_at, 1, instr(revoked_at, '.') - 1))
                     || rtrim(rtrim(substr(revoked_at, instr(revoked_at, '.'), length(revoked_at) - instr(revoked_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(revoked_at) || '+00:00'
            END
        WHEN instr(revoked_at, '.') > 0
        THEN datetime(substr(revoked_at, 1, instr(revoked_at, '.') - 1) || substr(revoked_at, length(revoked_at) - 5))
             || rtrim(rtrim(substr(revoked_at, instr(revoked_at, '.'), length(revoked_at) - 5 - instr(revoked_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(revoked_at) || '+00:00'
    END,
    revoked_at
)
WHERE typeof(revoked_at) = 'text'
  AND (
    revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      revoked_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(revoked_at, 'T') = 0
    )
  );

UPDATE tenant_api_keys
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE tenant_api_keys
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );

-- credential_vault_items
UPDATE credential_vault_items
SET last_used_at = COALESCE(
    CASE
        WHEN last_used_at LIKE '%Z' THEN
            CASE
                WHEN instr(last_used_at, '.') > 0
                THEN datetime(substr(last_used_at, 1, instr(last_used_at, '.') - 1))
                     || rtrim(rtrim(substr(last_used_at, instr(last_used_at, '.'), length(last_used_at) - instr(last_used_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(last_used_at) || '+00:00'
            END
        WHEN instr(last_used_at, '.') > 0
        THEN datetime(substr(last_used_at, 1, instr(last_used_at, '.') - 1) || substr(last_used_at, length(last_used_at) - 5))
             || rtrim(rtrim(substr(last_used_at, instr(last_used_at, '.'), length(last_used_at) - 5 - instr(last_used_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(last_used_at) || '+00:00'
    END,
    last_used_at
)
WHERE typeof(last_used_at) = 'text'
  AND (
    last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      last_used_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(last_used_at, 'T') = 0
    )
  );

UPDATE credential_vault_items
SET created_at = COALESCE(
    CASE
        WHEN created_at LIKE '%Z' THEN
            CASE
                WHEN instr(created_at, '.') > 0
                THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1))
                     || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - instr(created_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(created_at) || '+00:00'
            END
        WHEN instr(created_at, '.') > 0
        THEN datetime(substr(created_at, 1, instr(created_at, '.') - 1) || substr(created_at, length(created_at) - 5))
             || rtrim(rtrim(substr(created_at, instr(created_at, '.'), length(created_at) - 5 - instr(created_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(created_at) || '+00:00'
    END,
    created_at
)
WHERE typeof(created_at) = 'text'
  AND (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      created_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(created_at, 'T') = 0
    )
  );

UPDATE credential_vault_items
SET updated_at = COALESCE(
    CASE
        WHEN updated_at LIKE '%Z' THEN
            CASE
                WHEN instr(updated_at, '.') > 0
                THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1))
                     || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - instr(updated_at, '.')), '0'), '.')
                     || '+00:00'
                ELSE datetime(updated_at) || '+00:00'
            END
        WHEN instr(updated_at, '.') > 0
        THEN datetime(substr(updated_at, 1, instr(updated_at, '.') - 1) || substr(updated_at, length(updated_at) - 5))
             || rtrim(rtrim(substr(updated_at, instr(updated_at, '.'), length(updated_at) - 5 - instr(updated_at, '.')), '0'), '.')
             || '+00:00'
        ELSE datetime(updated_at) || '+00:00'
    END,
    updated_at
)
WHERE typeof(updated_at) = 'text'
  AND (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*[+-][0-9][0-9]:[0-9][0-9]'
    OR updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][ T][0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
  )
  AND NOT (
    updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]+00:00'
    OR (
      updated_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9].*[1-9]+00:00'
      AND instr(updated_at, 'T') = 0
    )
  );
