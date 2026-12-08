package dto

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupMapperExposesPromptInjectionOnlyToAdmins(t *testing.T) {
	group := &service.Group{
		ID:                     9,
		Name:                   "prompt-group",
		Platform:               service.PlatformAnthropic,
		Status:                 service.StatusActive,
		PromptInjectionEnabled: true,
		PromptInjectionMode:    service.PromptInjectionModeSystemAppend,
		PromptInjectionContent: "secret admin prompt",
	}

	userJSON, err := json.Marshal(GroupFromService(group))
	require.NoError(t, err)
	require.NotContains(t, string(userJSON), "prompt_injection_enabled")
	require.NotContains(t, string(userJSON), "prompt_injection_mode")
	require.NotContains(t, string(userJSON), "prompt_injection_content")
	require.NotContains(t, string(userJSON), "secret admin prompt")

	shallowJSON, err := json.Marshal(GroupFromServiceShallow(group))
	require.NoError(t, err)
	require.NotContains(t, string(shallowJSON), "prompt_injection_")

	adminJSON, err := json.Marshal(GroupFromServiceAdmin(group))
	require.NoError(t, err)
	require.Contains(t, string(adminJSON), `"prompt_injection_enabled":true`)
	require.Contains(t, string(adminJSON), `"prompt_injection_mode":"system_append"`)
	require.Contains(t, string(adminJSON), `"prompt_injection_content":"secret admin prompt"`)
}
