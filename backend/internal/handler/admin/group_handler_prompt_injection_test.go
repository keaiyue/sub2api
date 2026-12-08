package admin

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupRequestsDecodePromptInjection(t *testing.T) {
	var createReq CreateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{
		"name":"injected",
		"prompt_injection_enabled":true,
		"prompt_injection_mode":"system_append",
		"prompt_injection_content":"always be concise"
	}`), &createReq))
	require.True(t, createReq.PromptInjectionEnabled)
	require.Equal(t, service.PromptInjectionModeSystemAppend, createReq.PromptInjectionMode)
	require.Equal(t, "always be concise", createReq.PromptInjectionContent)

	var updateReq UpdateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{
		"prompt_injection_enabled":false,
		"prompt_injection_mode":"user_prepend",
		"prompt_injection_content":"draft text"
	}`), &updateReq))
	require.NotNil(t, updateReq.PromptInjectionEnabled)
	require.False(t, *updateReq.PromptInjectionEnabled)
	require.NotNil(t, updateReq.PromptInjectionMode)
	require.Equal(t, service.PromptInjectionModeUserPrepend, *updateReq.PromptInjectionMode)
	require.NotNil(t, updateReq.PromptInjectionContent)
	require.Equal(t, "draft text", *updateReq.PromptInjectionContent)

	var omitted UpdateGroupRequest
	require.NoError(t, json.Unmarshal([]byte(`{}`), &omitted))
	require.Nil(t, omitted.PromptInjectionEnabled)
	require.Nil(t, omitted.PromptInjectionMode)
	require.Nil(t, omitted.PromptInjectionContent)
}
