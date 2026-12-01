-- The old counts include the first token, which is outside the measured
-- duration. Subtract one for each saved request. Codex may have summed
-- several reply stretches, so reread the source to get the exact count
-- where possible. Keep the migrated estimate for vanished sources.
UPDATE requests SET gen_tokens = gen_tokens - 1
WHERE gen_tokens > 1 AND gen_ms > 0;

-- These adapters time a single stretch; their rows have been upgraded in place.
UPDATE source_files SET parser_version = 7 WHERE agent = 'claude-code' AND parser_version = 6;
UPDATE source_files SET parser_version = 3 WHERE agent = 'agy' AND parser_version = 2;

-- Force a full replay with the same record IDs, preserving collected history.
UPDATE source_files SET parser_version = 8, committed_off = 0, mtime_ms = -1
WHERE agent = 'codex' AND parser_version = 7;
