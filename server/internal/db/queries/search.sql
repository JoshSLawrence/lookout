-- name: PinCloseMatchThreshold :exec
-- Sets pg_trgm.word_similarity_threshold, which a close match's <% uses, until
-- the transaction ends, as SET LOCAL does (search.PinCloseMatchThreshold).
SELECT pg_catalog.set_config('pg_trgm.word_similarity_threshold', sqlc.arg(threshold)::text, true);
