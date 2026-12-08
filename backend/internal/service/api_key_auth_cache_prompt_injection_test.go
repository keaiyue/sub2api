package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPIKeyAuthSnapshotGroupPromptInjectionRoundtrip(t *testing.T) {
	groupID := int64(52)
	apiKey := &APIKey{
		ID:      84,
		UserID:  41,
		GroupID: &groupID,
		Key:     "sk-prompt-inject-roundtrip",
		Status:  StatusActive,
		User:    &User{ID: 41, Status: StatusActive},
		Group: &Group{
			ID:                     groupID,
			Name:                   "prompt-inject-roundtrip",
			Platform:               PlatformAnthropic,
			Status:                 StatusActive,
			Hydrated:               true,
			PromptInjectionEnabled: true,
			PromptInjectionMode:    PromptInjectionModeUserPrepend,
			PromptInjectionContent: "Follow policy strictly.",
		},
	}
	svc := &APIKeyService{}

	snapshot := svc.snapshotFromAPIKey(context.Background(), apiKey)
	require.Equal(t, 29, apiKeyAuthSnapshotVersion)
	require.Equal(t, apiKeyAuthSnapshotVersion, snapshot.Version)

	payload, err := json.Marshal(&APIKeyAuthCacheEntry{Snapshot: snapshot})
	require.NoError(t, err)
	require.Contains(t, string(payload), `"prompt_injection_enabled":true`)
	require.Contains(t, string(payload), `"prompt_injection_mode":"user_prepend"`)
	require.Contains(t, string(payload), `"prompt_injection_content":"Follow policy strictly."`)

	var cached APIKeyAuthCacheEntry
	require.NoError(t, json.Unmarshal(payload, &cached))

	materialized, used, err := svc.applyAuthCacheEntry(apiKey.Key, &cached)
	require.NoError(t, err)
	require.True(t, used)
	require.NotNil(t, materialized.Group)
	require.True(t, materialized.Group.Hydrated)
	require.True(t, materialized.Group.PromptInjectionEnabled)
	require.Equal(t, PromptInjectionModeUserPrepend, materialized.Group.PromptInjectionMode)
	require.Equal(t, "Follow policy strictly.", materialized.Group.PromptInjectionContent)

	// Stale v28 snapshot must be ignored so group prompt injection fields are reloaded from DB.
	stale := cached
	staleSnap := *cached.Snapshot
	staleSnap.Version = 28
	stale.Snapshot = &staleSnap
	_, used, err = svc.applyAuthCacheEntry(apiKey.Key, &stale)
	require.NoError(t, err)
	require.False(t, used)
}
