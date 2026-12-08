ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS prompt_injection_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS prompt_injection_mode VARCHAR(32) NOT NULL DEFAULT 'system_prepend',
    ADD COLUMN IF NOT EXISTS prompt_injection_content TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN groups.prompt_injection_enabled IS
    'Whether group-level prompt injection is enabled for requests routed through this group';
COMMENT ON COLUMN groups.prompt_injection_mode IS
    'Prompt injection placement mode: system_prepend, system_append, user_prepend, or user_append';
COMMENT ON COLUMN groups.prompt_injection_content IS
    'Prompt text injected into requests routed through this group (max 65536 UTF-8 bytes)';
