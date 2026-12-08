package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGroupPromptInjectionMigration(t *testing.T) {
	content, err := FS.ReadFile("253_group_prompt_injection.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql,
		"ADD COLUMN IF NOT EXISTS prompt_injection_enabled BOOLEAN NOT NULL DEFAULT FALSE")
	require.Contains(t, sql,
		"ADD COLUMN IF NOT EXISTS prompt_injection_mode VARCHAR(32) NOT NULL DEFAULT 'system_prepend'")
	require.Contains(t, sql,
		"ADD COLUMN IF NOT EXISTS prompt_injection_content TEXT NOT NULL DEFAULT ''")
	require.Contains(t, sql, "COMMENT ON COLUMN groups.prompt_injection_enabled")
	require.Contains(t, sql, "COMMENT ON COLUMN groups.prompt_injection_mode")
	require.Contains(t, sql, "COMMENT ON COLUMN groups.prompt_injection_content")
}
