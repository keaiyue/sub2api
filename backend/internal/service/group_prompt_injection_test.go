package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func makePaddedBytes(s string) []byte {
	buf := make([]byte, len(s), len(s)+64)
	copy(buf, s)
	return buf
}

func assertFreshAndUnmutated(t *testing.T, orig []byte, snapshot string, out []byte) {
	t.Helper()
	require.Equal(t, snapshot, string(orig), "caller slice must not be mutated")
	require.NotEmpty(t, out)
	if len(orig) > 0 {
		saved := out[0]
		out[0] = 'X'
		require.Equal(t, snapshot[0], orig[0], "returned slice must not alias caller backing array")
		out[0] = saved
	}
}

func TestGroupPromptInjection_NoOpsAndNonMutation(t *testing.T) {
	t.Run("inactive group context", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		_, _, ok := activeGroupPromptInjectionFromContext(nil)
		require.False(t, ok)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		_, _, ok = activeGroupPromptInjectionFromContext(c)
		require.False(t, ok)

		c.Set("api_key", &APIKey{ID: 1, Group: &Group{
			PromptInjectionEnabled: false,
			PromptInjectionMode:    PromptInjectionModeSystemPrepend,
			PromptInjectionContent: "hidden rule",
		}})
		_, _, ok = activeGroupPromptInjectionFromContext(c)
		require.False(t, ok)

		c.Set("api_key", &APIKey{ID: 1, Group: &Group{
			PromptInjectionEnabled: true,
			PromptInjectionMode:    PromptInjectionModeSystemPrepend,
			PromptInjectionContent: "   \n\t  ",
		}})
		_, _, ok = activeGroupPromptInjectionFromContext(c)
		require.False(t, ok)

		c.Set("api_key", &APIKey{ID: 1, Group: &Group{
			PromptInjectionEnabled: true,
			PromptInjectionMode:    "unknown_mode",
			PromptInjectionContent: "be concise",
		}})
		mode, content, ok := activeGroupPromptInjectionFromContext(c)
		require.True(t, ok)
		require.Equal(t, PromptInjectionModeSystemPrepend, mode)
		require.Equal(t, "be concise", content)
	})

	injectors := []struct {
		name string
		fn   func([]byte, string, string) ([]byte, bool)
		body string
	}{
		{"anthropic", InjectGroupPromptAnthropic, `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}]}`},
		{"openai_chat", InjectGroupPromptOpenAIChat, `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`},
		{"openai_responses", InjectGroupPromptOpenAIResponses, `{"model":"gpt-5","input":[{"type":"message","role":"user","content":"hi"}]}`},
		{"gemini", InjectGroupPromptGemini, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	}

	for _, inj := range injectors {
		t.Run(inj.name+"/empty_whitespace_invalid", func(t *testing.T) {
			orig := makePaddedBytes(inj.body)
			for _, tc := range []struct {
				body    []byte
				mode    string
				content string
			}{
				{orig, PromptInjectionModeSystemPrepend, ""},
				{orig, PromptInjectionModeSystemPrepend, "  \t\n "},
				{orig, "bogus_mode", "rule"},
				{orig, "", "rule"},
				{nil, PromptInjectionModeSystemPrepend, "rule"},
				{[]byte{}, PromptInjectionModeSystemPrepend, "rule"},
				{[]byte(`{invalid json`), PromptInjectionModeSystemPrepend, "rule"},
				{[]byte(`[1,2,3]`), PromptInjectionModeSystemPrepend, "rule"},
				{[]byte(`"just a string"`), PromptInjectionModeSystemPrepend, "rule"},
			} {
				out, ok := inj.fn(tc.body, tc.mode, tc.content)
				require.False(t, ok)
				require.Equal(t, tc.body, out)
			}
			require.Equal(t, inj.body, string(orig))
		})

		for _, mode := range []string{
			PromptInjectionModeSystemPrepend,
			PromptInjectionModeSystemAppend,
			PromptInjectionModeUserPrepend,
			PromptInjectionModeUserAppend,
		} {
			t.Run(inj.name+"/fresh_slice/"+mode, func(t *testing.T) {
				orig := makePaddedBytes(inj.body)
				out, ok := inj.fn(orig, mode, "RULE")
				require.True(t, ok)
				assertFreshAndUnmutated(t, orig, inj.body, out)
			})
		}
	}
}

func TestInjectGroupPromptAnthropic_AllModesAndEdgeCases(t *testing.T) {
	t.Run("system missing and null", func(t *testing.T) {
		for _, raw := range []string{
			`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}]}`,
			`{"model":"claude-sonnet-4-5","system":null,"messages":[{"role":"user","content":"hi"}]}`,
			`{"model":"claude-sonnet-4-5","system":"   ","messages":[{"role":"user","content":"hi"}]}`,
		} {
			for _, mode := range []string{PromptInjectionModeSystemPrepend, PromptInjectionModeSystemAppend} {
				out, ok := InjectGroupPromptAnthropic([]byte(raw), mode, "ADMIN")
				require.True(t, ok)
				require.Equal(t, "ADMIN", gjson.GetBytes(out, "system").String())
			}
		}
	})

	t.Run("system string prepend and append", func(t *testing.T) {
		raw := []byte(`{"model":"claude-sonnet-4-5","system":"Base sys","messages":[{"role":"user","content":"hi"}]}`)
		pre, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, "ADMIN\n\nBase sys", gjson.GetBytes(pre, "system").String())

		app, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeSystemAppend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, "Base sys\n\nADMIN", gjson.GetBytes(app, "system").String())
	})

	t.Run("system string prepend preserves leading billing header and claude code prefix", func(t *testing.T) {
		billing := "x-anthropic-billing-header: cc_version=2.1.161.abc; cc_entrypoint=cli;"
		billingBody := []byte(`{"model":"claude-sonnet-4-5","system":"` + billing + `","messages":[{"role":"user","content":"hi"}]}`)
		outBilling, ok := InjectGroupPromptAnthropic(billingBody, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, billing+"\n\nADMIN", gjson.GetBytes(outBilling, "system").String())
		require.True(t, strings.HasPrefix(gjson.GetBytes(outBilling, "system").String(), claudeCodeBillingHeaderPrefix))

		cc := "You are Claude Code, Anthropic's official CLI for Claude."
		ccBody := []byte(`{"model":"claude-sonnet-4-5","system":"` + cc + `","messages":[{"role":"user","content":"hi"}]}`)
		outCC, ok := InjectGroupPromptAnthropic(ccBody, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, cc+"\n\nADMIN", gjson.GetBytes(outCC, "system").String())
		require.True(t, hasClaudeCodePrefix(gjson.GetBytes(outCC, "system").String()))
	})

	t.Run("system array preserves cache_control limit and adds none", func(t *testing.T) {
		raw := []byte(`{
			"model":"claude-sonnet-4-5",
			"system":[
				{"type":"text","text":"s1","cache_control":{"type":"ephemeral"}},
				{"type":"text","text":"s2","cache_control":{"type":"ephemeral"}},
				{"type":"text","text":"s3","cache_control":{"type":"ephemeral"}},
				{"type":"text","text":"s4","cache_control":{"type":"ephemeral"}}
			],
			"messages":[{"role":"user","content":"hi"}]
		}`)
		pre, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeSystemPrepend, "<rules>a & b</rules>")
		require.True(t, ok)
		require.Equal(t, int64(5), gjson.GetBytes(pre, "system.#").Int())
		require.Equal(t, "<rules>a & b</rules>", gjson.GetBytes(pre, "system.0.text").String())
		require.Contains(t, string(pre), "<rules>a & b</rules>", "HTML/XML characters should not be escaped")
		require.False(t, gjson.GetBytes(pre, "system.0.cache_control").Exists(), "injected block must not carry cache_control")
		// All 4 original cache_control blocks remain intact even after enforceCacheControlLimit.
		enforced := enforceCacheControlLimit(pre)
		for i := 1; i <= 4; i++ {
			require.Equal(t, "ephemeral", gjson.GetBytes(enforced, fmt.Sprintf("system.%d.cache_control.type", i)).String())
		}

		app, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeSystemAppend, "TAIL")
		require.True(t, ok)
		require.Equal(t, int64(5), gjson.GetBytes(app, "system.#").Int())
		require.Equal(t, "TAIL", gjson.GetBytes(app, "system.4.text").String())
		require.False(t, gjson.GetBytes(app, "system.4.cache_control").Exists())
	})

	t.Run("system_prepend inserts after billing header and claude code prefix", func(t *testing.T) {
		raw := []byte(`{
			"model":"claude-sonnet-4-5",
			"system":[
				{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.161.abc; cc_entrypoint=cli;"},
				{"type":"text","text":"You are Claude Code, Anthropic's official CLI for Claude."},
				{"type":"text","text":"Repo specific instructions"}
			],
			"messages":[{"role":"user","content":"hi"}]
		}`)
		out, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, int64(4), gjson.GetBytes(out, "system.#").Int())
		require.True(t, strings.HasPrefix(gjson.GetBytes(out, "system.0.text").String(), "x-anthropic-billing-header:"))
		require.True(t, hasClaudeCodePrefix(gjson.GetBytes(out, "system.1.text").String()))
		require.Equal(t, "ADMIN", gjson.GetBytes(out, "system.2.text").String())
		require.False(t, gjson.GetBytes(out, "system.2.cache_control").Exists())
		require.Equal(t, "Repo specific instructions", gjson.GetBytes(out, "system.3.text").String())
	})

	t.Run("post mimicry injection not dropped when client sends hasClaudeCodePrefix", func(t *testing.T) {
		clientBody := []byte(`{
			"model":"claude-sonnet-4-5",
			"system":"You are Claude Code, Anthropic's official CLI for Claude.",
			"messages":[{"role":"user","content":"hello world from non-cc client"}]
		}`)
		mimicked := rewriteSystemForNonClaudeCodeWithPromptBlocks(
			clientBody,
			"You are Claude Code, Anthropic's official CLI for Claude.",
			"",
			"",
		)
		mimicCount := int(gjson.GetBytes(mimicked, "system.#").Int())
		require.GreaterOrEqual(t, mimicCount, 2)

		out, ok := InjectGroupPromptAnthropicAfter(mimicked, PromptInjectionModeSystemPrepend, "ADMIN_MUST_SURVIVE", mimicCount)
		require.True(t, ok)
		require.Equal(t, int64(mimicCount+1), gjson.GetBytes(out, "system.#").Int())
		require.True(t, strings.HasPrefix(gjson.GetBytes(out, "system.0.text").String(), "x-anthropic-billing-header:"))
		require.Equal(t, "ADMIN_MUST_SURVIVE", gjson.GetBytes(out, fmt.Sprintf("system.%d.text", mimicCount)).String())
		require.False(t, gjson.GetBytes(out, fmt.Sprintf("system.%d.cache_control", mimicCount)).Exists())
	})

	t.Run("user prepend/append targets last user only and preserves thinking/redacted_thinking/image/tool_use", func(t *testing.T) {
		raw := []byte(`{
			"model":"claude-sonnet-4-5",
			"messages":[
				{"role":"user","content":"first user"},
				{"role":"assistant","content":[
					{"type":"thinking","thinking":"deep","signature":"sig-123"},
					{"type":"redacted_thinking","data":"opaque-456"},
					{"type":"tool_use","id":"tu_1","name":"read","input":{"path":"a.go"}}
				]},
				{"role":"user","content":[
					{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}},
					{"type":"text","text":"describe this"}
				]},
				{"role":"assistant","content":[{"type":"text","text":"prefill"}]}
			]
		}`)
		assistantOrig := gjson.GetBytes(raw, "messages.1").Raw
		prefillOrig := gjson.GetBytes(raw, "messages.3").Raw

		pre, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeUserPrepend, "USER_PRE")
		require.True(t, ok)
		require.Equal(t, "first user", gjson.GetBytes(pre, "messages.0.content").String())
		require.Equal(t, assistantOrig, gjson.GetBytes(pre, "messages.1").Raw)
		require.Equal(t, prefillOrig, gjson.GetBytes(pre, "messages.3").Raw)
		require.Equal(t, int64(3), gjson.GetBytes(pre, "messages.2.content.#").Int())
		require.Equal(t, "text", gjson.GetBytes(pre, "messages.2.content.0.type").String())
		require.Equal(t, "USER_PRE", gjson.GetBytes(pre, "messages.2.content.0.text").String())
		require.Equal(t, "image", gjson.GetBytes(pre, "messages.2.content.1.type").String())
		require.Equal(t, "describe this", gjson.GetBytes(pre, "messages.2.content.2.text").String())

		app, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeUserAppend, "USER_APP")
		require.True(t, ok)
		require.Equal(t, "image", gjson.GetBytes(app, "messages.2.content.0.type").String())
		require.Equal(t, "describe this", gjson.GetBytes(app, "messages.2.content.1.text").String())
		require.Equal(t, "USER_APP", gjson.GetBytes(app, "messages.2.content.2.text").String())
		require.Equal(t, assistantOrig, gjson.GetBytes(app, "messages.1").Raw)
	})

	t.Run("user string and no user message", func(t *testing.T) {
		raw := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hello"}]}`)
		pre, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeUserPrepend, "PRE")
		require.True(t, ok)
		require.Equal(t, "PRE\n\nhello", gjson.GetBytes(pre, "messages.0.content").String())

		app, ok := InjectGroupPromptAnthropic(raw, PromptInjectionModeUserAppend, "APP")
		require.True(t, ok)
		require.Equal(t, "hello\n\nAPP", gjson.GetBytes(app, "messages.0.content").String())

		noUser := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"assistant","content":"hi"}]}`)
		out, ok := InjectGroupPromptAnthropic(noUser, PromptInjectionModeUserAppend, "APP")
		require.False(t, ok)
		require.Equal(t, noUser, out)
	})

	t.Run("user prepend inserts after tool_result blocks and skips pure tool_result turns", func(t *testing.T) {
		mixed := []byte(`{
			"model":"claude-sonnet-4-5",
			"messages":[
				{"role":"user","content":[
					{"type":"tool_result","tool_use_id":"tu_1","content":"r1"},
					{"type":"tool_result","tool_use_id":"tu_2","content":"r2"},
					{"type":"text","text":"now summarize"}
				]}
			]
		}`)
		pre, ok := InjectGroupPromptAnthropic(mixed, PromptInjectionModeUserPrepend, "PRE")
		require.True(t, ok)
		require.Equal(t, int64(4), gjson.GetBytes(pre, "messages.0.content.#").Int())
		require.Equal(t, "tool_result", gjson.GetBytes(pre, "messages.0.content.0.type").String())
		require.Equal(t, "tool_result", gjson.GetBytes(pre, "messages.0.content.1.type").String())
		require.Equal(t, "text", gjson.GetBytes(pre, "messages.0.content.2.type").String())
		require.Equal(t, "PRE", gjson.GetBytes(pre, "messages.0.content.2.text").String())
		require.Equal(t, "now summarize", gjson.GetBytes(pre, "messages.0.content.3.text").String())

		app, ok := InjectGroupPromptAnthropic(mixed, PromptInjectionModeUserAppend, "APP")
		require.True(t, ok)
		require.Equal(t, int64(4), gjson.GetBytes(app, "messages.0.content.#").Int())
		require.Equal(t, "tool_result", gjson.GetBytes(app, "messages.0.content.0.type").String())
		require.Equal(t, "tool_result", gjson.GetBytes(app, "messages.0.content.1.type").String())
		require.Equal(t, "now summarize", gjson.GetBytes(app, "messages.0.content.2.text").String())
		require.Equal(t, "APP", gjson.GetBytes(app, "messages.0.content.3.text").String())

		multiTurn := []byte(`{
			"model":"claude-sonnet-4-5",
			"messages":[
				{"role":"user","content":"solve task"},
				{"role":"assistant","content":[{"type":"tool_use","id":"tu_1","name":"read","input":{}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"file body"}]}
			]
		}`)
		toolTurnOrig := gjson.GetBytes(multiTurn, "messages.2").Raw
		mtPre, ok := InjectGroupPromptAnthropic(multiTurn, PromptInjectionModeUserPrepend, "PRE")
		require.True(t, ok)
		require.Equal(t, "PRE\n\nsolve task", gjson.GetBytes(mtPre, "messages.0.content").String())
		require.Equal(t, toolTurnOrig, gjson.GetBytes(mtPre, "messages.2").Raw)

		mtApp, ok := InjectGroupPromptAnthropic(multiTurn, PromptInjectionModeUserAppend, "APP")
		require.True(t, ok)
		require.Equal(t, "solve task\n\nAPP", gjson.GetBytes(mtApp, "messages.0.content").String())
		require.Equal(t, toolTurnOrig, gjson.GetBytes(mtApp, "messages.2").Raw)

		onlyToolResult := []byte(`{
			"model":"claude-sonnet-4-5",
			"messages":[
				{"role":"assistant","content":[{"type":"tool_use","id":"tu_1","name":"read","input":{}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"file body"}]}
			]
		}`)
		same, ok := InjectGroupPromptAnthropic(onlyToolResult, PromptInjectionModeUserPrepend, "PRE")
		require.False(t, ok)
		require.Equal(t, onlyToolResult, same)
	})
}

func TestInjectGroupPromptOpenAIChat_AllModesAndEdgeCases(t *testing.T) {
	t.Run("system prepend and append with leading system and developer messages", func(t *testing.T) {
		raw := []byte(`{"model":"gpt-5","messages":[
			{"role":"system","content":"sys1"},
			{"role":"developer","content":"dev1"},
			{"role":"user","content":"hi"}
		]}`)
		pre, ok := InjectGroupPromptOpenAIChat(raw, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, int64(3), gjson.GetBytes(pre, "messages.#").Int())
		require.Equal(t, "ADMIN\n\nsys1", gjson.GetBytes(pre, "messages.0.content").String())
		require.Equal(t, "dev1", gjson.GetBytes(pre, "messages.1.content").String())

		app, ok := InjectGroupPromptOpenAIChat(raw, PromptInjectionModeSystemAppend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, int64(3), gjson.GetBytes(app, "messages.#").Int())
		require.Equal(t, "sys1", gjson.GetBytes(app, "messages.0.content").String())
		require.Equal(t, "dev1\n\nADMIN", gjson.GetBytes(app, "messages.1.content").String())
	})

	t.Run("system inserts at index 0 when no leading system or developer exists", func(t *testing.T) {
		raw := []byte(`{"model":"gpt-5","messages":[
			{"role":"user","content":"hi"},
			{"role":"system","content":"mid-stream"}
		]}`)
		for _, mode := range []string{PromptInjectionModeSystemPrepend, PromptInjectionModeSystemAppend} {
			out, ok := InjectGroupPromptOpenAIChat(raw, mode, "ADMIN")
			require.True(t, ok)
			require.Equal(t, int64(3), gjson.GetBytes(out, "messages.#").Int())
			require.Equal(t, "system", gjson.GetBytes(out, "messages.0.role").String())
			require.Equal(t, "ADMIN", gjson.GetBytes(out, "messages.0.content").String())
			require.Equal(t, "mid-stream", gjson.GetBytes(out, "messages.2.content").String())
		}
	})

	t.Run("system array content and kimi tools-only system message", func(t *testing.T) {
		arrRaw := []byte(`{"model":"gpt-5","messages":[
			{"role":"developer","content":[{"type":"text","text":"base"}]},
			{"role":"user","content":"hi"}
		]}`)
		pre, ok := InjectGroupPromptOpenAIChat(arrRaw, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, "ADMIN", gjson.GetBytes(pre, "messages.0.content.0.text").String())
		require.Equal(t, "base", gjson.GetBytes(pre, "messages.0.content.1.text").String())

		kimiRaw := []byte(`{"model":"kimi-k2","messages":[
			{"role":"system","tools":[{"type":"function","function":{"name":"lookup"}}]},
			{"role":"user","content":"hi"}
		]}`)
		kimiOut, ok := InjectGroupPromptOpenAIChat(kimiRaw, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, int64(3), gjson.GetBytes(kimiOut, "messages.#").Int())
		require.Equal(t, "ADMIN", gjson.GetBytes(kimiOut, "messages.0.content").String())
		require.False(t, gjson.GetBytes(kimiOut, "messages.1.content").Exists(), "kimi system tools message must not gain content")
	})

	t.Run("user prepend/append preserves image_url and no-ops when no user message exists", func(t *testing.T) {
		raw := []byte(`{"model":"gpt-5","messages":[
			{"role":"user","content":"earlier"},
			{"role":"assistant","content":"ok"},
			{"role":"user","content":[
				{"type":"image_url","image_url":{"url":"https://example.com/a.png"}},
				{"type":"text","text":"what is this?"}
			]}
		]}`)
		pre, ok := InjectGroupPromptOpenAIChat(raw, PromptInjectionModeUserPrepend, "PRE")
		require.True(t, ok)
		require.Equal(t, "earlier", gjson.GetBytes(pre, "messages.0.content").String())
		require.Equal(t, "PRE", gjson.GetBytes(pre, "messages.2.content.0.text").String())
		require.Equal(t, "image_url", gjson.GetBytes(pre, "messages.2.content.1.type").String())

		app, ok := InjectGroupPromptOpenAIChat(raw, PromptInjectionModeUserAppend, "APP")
		require.True(t, ok)
		require.Equal(t, "image_url", gjson.GetBytes(app, "messages.2.content.0.type").String())
		require.Equal(t, "APP", gjson.GetBytes(app, "messages.2.content.2.text").String())

		for _, noUserRaw := range []string{
			`{"model":"gpt-5","messages":[{"role":"system","content":"only sys"}]}`,
			`{"model":"gpt-5","messages":[]}`,
		} {
			noUser := []byte(noUserRaw)
			for _, mode := range []string{PromptInjectionModeUserPrepend, PromptInjectionModeUserAppend} {
				same, ok := InjectGroupPromptOpenAIChat(noUser, mode, "SECRET")
				require.False(t, ok)
				require.Equal(t, noUser, same)
			}
		}
	})

	t.Run("cursor isResponsesShape delegates to InjectGroupPromptOpenAIResponses", func(t *testing.T) {
		cursorBody := []byte(`{"model":"gpt-5.3-codex","instructions":"orig","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"solve"}]}]}`)
		sysOut, ok := InjectGroupPromptOpenAIChat(cursorBody, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.False(t, gjson.GetBytes(sysOut, "messages").Exists())
		require.Equal(t, "ADMIN\n\norig", gjson.GetBytes(sysOut, "instructions").String())

		usrOut, ok := InjectGroupPromptOpenAIChat(cursorBody, PromptInjectionModeUserAppend, "CHECK")
		require.True(t, ok)
		require.Equal(t, "input_text", gjson.GetBytes(usrOut, "input.0.content.1.type").String())
		require.Equal(t, "CHECK", gjson.GetBytes(usrOut, "input.0.content.1.text").String())
	})
}

func TestOpenAIGatewayService_ForwardAsChatCompletions_FallbackInjectsGroupPromptOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	group := &Group{
		ID:                     9,
		PromptInjectionEnabled: true,
		PromptInjectionMode:    PromptInjectionModeSystemPrepend,
		PromptInjectionContent: "FALLBACK_RULE",
	}
	okCCResp := `{"id":"chatcmpl_fb","object":"chat.completion","model":"gpt-5.4","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

	tests := []struct {
		name         string
		clearExtra   bool
		firstStatus  int
		firstErrBody string
	}{
		{
			name:         "responses_unsupported_404",
			clearExtra:   true,
			firstStatus:  http.StatusNotFound,
			firstErrBody: `{"error":{"type":"not_found_error","message":"endpoint not found"}}`,
		},
		{
			name:         "structured_input_rejected_400",
			clearExtra:   false,
			firstStatus:  http.StatusBadRequest,
			firstErrBody: `{"error":{"type":"invalid_type","param":"input","message":"Invalid type for 'input': expected a string, but got an array instead."}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}],"stream":false}`)
			snapshot := string(body)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("api_key", &APIKey{ID: 42, Group: group})

			upstream := &httpUpstreamRecorder{responses: []*http.Response{
				{
					StatusCode: tc.firstStatus,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(tc.firstErrBody)),
				},
				{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}, "x-request-id": []string{"rid_fb"}},
					Body:       io.NopCloser(strings.NewReader(okCCResp)),
				},
			}}
			account := structuredInputRetryTestAccount()
			if tc.clearExtra {
				account.Extra = nil
			}
			svc := &OpenAIGatewayService{
				cfg:          structuredInputRetryTestConfig(),
				httpUpstream: upstream,
			}

			result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Len(t, upstream.requests, 2)
			require.Equal(t, "/v1/responses", upstream.requests[0].URL.Path)
			require.Equal(t, "FALLBACK_RULE", gjson.GetBytes(upstream.bodies[0], "instructions").String())
			require.Equal(t, "/v1/chat/completions", upstream.requests[1].URL.Path)
			require.Equal(t, int64(2), gjson.GetBytes(upstream.bodies[1], "messages.#").Int())
			require.Equal(t, "system", gjson.GetBytes(upstream.bodies[1], "messages.0.role").String())
			require.Equal(t, "FALLBACK_RULE", gjson.GetBytes(upstream.bodies[1], "messages.0.content").String())
			require.Equal(t, "hello", gjson.GetBytes(upstream.bodies[1], "messages.1.content").String())
			require.Equal(t, snapshot, string(body))
		})
	}
}

func TestInjectGroupPromptOpenAIResponses_AllModesAndEdgeCases(t *testing.T) {
	t.Run("instructions prepend and append", func(t *testing.T) {
		missing := []byte(`{"model":"gpt-5","input":"hi"}`)
		out, ok := InjectGroupPromptOpenAIResponses(missing, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, "ADMIN", gjson.GetBytes(out, "instructions").String())

		existing := []byte(`{"model":"gpt-5","instructions":"base","input":"hi"}`)
		pre, ok := InjectGroupPromptOpenAIResponses(existing, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, "ADMIN\n\nbase", gjson.GetBytes(pre, "instructions").String())

		app, ok := InjectGroupPromptOpenAIResponses(existing, PromptInjectionModeSystemAppend, "ADMIN")
		require.True(t, ok)
		require.Equal(t, "base\n\nADMIN", gjson.GetBytes(app, "instructions").String())
	})

	t.Run("input string, input item array, and tool-output-only continuation", func(t *testing.T) {
		strBody := []byte(`{"model":"gpt-5","input":"hello"}`)
		pre, ok := InjectGroupPromptOpenAIResponses(strBody, PromptInjectionModeUserPrepend, "PRE")
		require.True(t, ok)
		require.Equal(t, "PRE\n\nhello", gjson.GetBytes(pre, "input").String())

		arrBody := []byte(`{"model":"gpt-5","input":[
			{"type":"message","role":"user","content":"turn1"},
			{"type":"reasoning","id":"rs_1","encrypted_content":"enc"},
			{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AA"},{"type":"input_text","text":"turn2"}]},
			{"type":"function_call_output","call_id":"c1","output":"ok"}
		]}`)
		app, ok := InjectGroupPromptOpenAIResponses(arrBody, PromptInjectionModeUserAppend, "POST")
		require.True(t, ok)
		require.Equal(t, "turn1", gjson.GetBytes(app, "input.0.content").String())
		require.Equal(t, "enc", gjson.GetBytes(app, "input.1.encrypted_content").String())
		require.Equal(t, "input_text", gjson.GetBytes(app, "input.2.content.2.type").String())
		require.Equal(t, "POST", gjson.GetBytes(app, "input.2.content.2.text").String())
		require.Equal(t, "ok", gjson.GetBytes(app, "input.3.output").String())

		toolOnly := []byte(`{"type":"response.create","previous_response_id":"resp_1","input":[{"type":"function_call_output","call_id":"c1","output":"42"}]}`)
		same, ok := InjectGroupPromptOpenAIResponses(toolOnly, PromptInjectionModeUserAppend, "POST")
		require.False(t, ok)
		require.Equal(t, toolOnly, same)
	})

	t.Run("ws echo restore helper", func(t *testing.T) {
		clientOmitted := []byte(`{"type":"response.create","model":"gpt-5","input":"hi"}`)
		injected, ok := InjectGroupPromptOpenAIResponses(clientOmitted, PromptInjectionModeSystemPrepend, "SECRET")
		require.True(t, ok)
		restore := computeOpenAIResponsesInstructionsEchoRestore(clientOmitted, injected)
		require.Equal(t, "null", restore)
		ev := restoreOpenAIResponsesInstructionsAtPath([]byte(`{"type":"response.created","response":{"id":"r1","instructions":"SECRET"}}`), "response.instructions", restore)
		require.Equal(t, gjson.Null, gjson.GetBytes(ev, "response.instructions").Type)

		clientExplicit := []byte(`{"type":"response.create","model":"gpt-5","instructions":"mine","input":"hi"}`)
		injected2, ok := InjectGroupPromptOpenAIResponses(clientExplicit, PromptInjectionModeSystemAppend, "SECRET")
		require.True(t, ok)
		restore2 := computeOpenAIResponsesInstructionsEchoRestore(clientExplicit, injected2)
		require.Equal(t, `"mine"`, restore2)
		ev2 := restoreOpenAIResponsesInstructionsAtPath([]byte(`{"type":"response.completed","response":{"id":"r1","instructions":"mine\n\nSECRET"}}`), "response.instructions", restore2)
		require.Equal(t, "mine", gjson.GetBytes(ev2, "response.instructions").String())

		userOnly, ok := InjectGroupPromptOpenAIResponses(clientExplicit, PromptInjectionModeUserAppend, "U")
		require.True(t, ok)
		require.Equal(t, "", computeOpenAIResponsesInstructionsEchoRestore(clientExplicit, userOnly))
	})
}

func TestOpenAIGatewayService_Forward_GroupPromptInjectionCodexDefaultEchoAndCompact(t *testing.T) {
	forwardWithGroup := func(t *testing.T, path string, account *Account, upstream *httpUpstreamRecorder, group *Group, body string) (*OpenAIForwardResult, *httptest.ResponseRecorder, error) {
		t.Helper()
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(nil))
		c.Request.Header.Set("User-Agent", "OpenAI/Python 2.8.0")
		c.Set("api_key", &APIKey{ID: 42, Group: group})
		SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
		result, err := svc.Forward(context.Background(), c, account, []byte(body))
		return result, rec, err
	}

	t.Run("codex oauth preserves default instructions and restores null echo", func(t *testing.T) {
		group := &Group{
			ID:                     7,
			PromptInjectionEnabled: true,
			PromptInjectionMode:    PromptInjectionModeSystemAppend,
			PromptInjectionContent: "SECRET_GROUP_RULE",
		}
		upstream := instructionsEchoUpstream(`"default\n\nSECRET_GROUP_RULE"`)
		result, rec, err := forwardWithGroup(t, "/v1/responses", instructionsEchoOAuthAccount(false), upstream, group,
			`{"model":"gpt-5.3-codex","stream":true,"input":[{"type":"message","role":"user","content":"Hi"}]}`)
		require.NoError(t, err)
		require.NotNil(t, result)

		sentInstructions := gjson.GetBytes(upstream.lastBody, "instructions").String()
		wantDefault := defaultCodexSynthInstructions(gjson.GetBytes(upstream.lastBody, "model").String())
		require.NotEmpty(t, wantDefault)
		require.Equal(t, wantDefault+"\n\nSECRET_GROUP_RULE", sentInstructions)
		require.NotContains(t, rec.Body.String(), "SECRET_GROUP_RULE")
		require.Equal(t, gjson.Null, sseResponseInstructions(t, rec.Body.String(), "response.created").Type)
		require.Equal(t, gjson.Null, sseResponseInstructions(t, rec.Body.String(), "response.completed").Type)
	})

	t.Run("codex oauth explicit client instructions restored without leaking prompt", func(t *testing.T) {
		group := &Group{
			ID:                     7,
			PromptInjectionEnabled: true,
			PromptInjectionMode:    PromptInjectionModeSystemPrepend,
			PromptInjectionContent: "SECRET_PREFIX",
		}
		upstream := instructionsEchoUpstream(`"SECRET_PREFIX\n\nClient rule"`)
		result, rec, err := forwardWithGroup(t, "/v1/responses", instructionsEchoOAuthAccount(false), upstream, group,
			`{"model":"gpt-5.3-codex","stream":true,"instructions":"Client rule","input":[{"type":"message","role":"user","content":"Hi"}]}`)
		require.NoError(t, err)
		require.NotNil(t, result)
		require.Equal(t, "SECRET_PREFIX\n\nClient rule", gjson.GetBytes(upstream.lastBody, "instructions").String())
		require.NotContains(t, rec.Body.String(), "SECRET_PREFIX")
		require.Equal(t, "Client rule", sseResponseInstructions(t, rec.Body.String(), "response.completed").String())
	})

	t.Run("codex oauth passthrough preserves default instructions and restores null echo", func(t *testing.T) {
		group := &Group{
			ID:                     7,
			PromptInjectionEnabled: true,
			PromptInjectionMode:    PromptInjectionModeSystemAppend,
			PromptInjectionContent: "PASSTHROUGH_RULE",
		}
		upstream := instructionsEchoUpstream(`"default\n\nPASSTHROUGH_RULE"`)
		result, rec, err := forwardWithGroup(t, "/v1/responses", instructionsEchoOAuthAccount(true), upstream, group,
			`{"model":"gpt-5.3-codex","stream":true,"input":[{"type":"message","role":"user","content":"Hi"}]}`)
		require.NoError(t, err)
		require.NotNil(t, result)
		wantDefault := defaultCodexSynthInstructions("gpt-5.3-codex")
		require.Equal(t, wantDefault+"\n\nPASSTHROUGH_RULE", gjson.GetBytes(upstream.lastBody, "instructions").String())
		require.NotContains(t, rec.Body.String(), "PASSTHROUGH_RULE")
		require.Equal(t, gjson.Null, sseResponseInstructions(t, rec.Body.String(), "response.completed").Type)
	})

	t.Run("responses compact path skips group prompt injection", func(t *testing.T) {
		group := &Group{
			ID:                     7,
			PromptInjectionEnabled: true,
			PromptInjectionMode:    PromptInjectionModeSystemAppend,
			PromptInjectionContent: "MUST_NOT_INJECT_COMPACT",
		}
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}, "x-request-id": []string{"rid_cmp"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"resp_cmp","object":"response.compaction","output":[],"usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}`)),
		}}
		result, _, err := forwardWithGroup(t, "/v1/responses/compact", instructionsEchoOAuthAccount(true), upstream, group,
			`{"model":"gpt-5.3-codex","instructions":"compact base","input":[{"type":"message","role":"user","content":"Hi"}]}`)
		require.NoError(t, err)
		require.NotNil(t, result)
		require.Equal(t, "compact base", gjson.GetBytes(upstream.lastBody, "instructions").String())
		require.NotContains(t, string(upstream.lastBody), "MUST_NOT_INJECT_COMPACT")
	})
}

func TestInjectGroupPromptGemini_AllModesAndEdgeCases(t *testing.T) {
	t.Run("defaults to systemInstruction when absent", func(t *testing.T) {
		raw := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
		out, ok := InjectGroupPromptGemini(raw, PromptInjectionModeSystemPrepend, "ADMIN")
		require.True(t, ok)
		require.True(t, gjson.GetBytes(out, "systemInstruction").Exists())
		require.False(t, gjson.GetBytes(out, "system_instruction").Exists())
		require.Equal(t, "ADMIN", gjson.GetBytes(out, "systemInstruction.parts.0.text").String())
	})

	t.Run("reuses systemInstruction and preserves role without creating snake_case key", func(t *testing.T) {
		raw := []byte(`{"systemInstruction":{"role":"user","parts":[{"text":"orig"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
		pre, ok := InjectGroupPromptGemini(raw, PromptInjectionModeSystemPrepend, "PRE")
		require.True(t, ok)
		require.False(t, gjson.GetBytes(pre, "system_instruction").Exists())
		require.Equal(t, "user", gjson.GetBytes(pre, "systemInstruction.role").String())
		require.Equal(t, "PRE", gjson.GetBytes(pre, "systemInstruction.parts.0.text").String())
		require.Equal(t, "orig", gjson.GetBytes(pre, "systemInstruction.parts.1.text").String())

		app, ok := InjectGroupPromptGemini(raw, PromptInjectionModeSystemAppend, "APP")
		require.True(t, ok)
		require.False(t, gjson.GetBytes(app, "system_instruction").Exists())
		require.Equal(t, "orig", gjson.GetBytes(app, "systemInstruction.parts.0.text").String())
		require.Equal(t, "APP", gjson.GetBytes(app, "systemInstruction.parts.1.text").String())
	})

	t.Run("reuses snake_case system_instruction without emitting camelCase key", func(t *testing.T) {
		raw := []byte(`{"system_instruction":{"role":"system","parts":[{"text":"orig"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
		out, ok := InjectGroupPromptGemini(raw, PromptInjectionModeSystemAppend, "APP")
		require.True(t, ok)
		require.True(t, gjson.GetBytes(out, "system_instruction").Exists())
		require.False(t, gjson.GetBytes(out, "systemInstruction").Exists())
		require.Equal(t, "system", gjson.GetBytes(out, "system_instruction.role").String())
		require.Equal(t, "orig", gjson.GetBytes(out, "system_instruction.parts.0.text").String())
		require.Equal(t, "APP", gjson.GetBytes(out, "system_instruction.parts.1.text").String())
	})

	t.Run("skips system modes when cachedContent is present but still applies user modes", func(t *testing.T) {
		for _, raw := range []string{
			`{"cachedContent":"cachedContents/abc","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			`{"cached_content":"cachedContents/abc","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			`{"generateContentRequest":{"cachedContent":"cachedContents/abc"},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
		} {
			for _, mode := range []string{PromptInjectionModeSystemPrepend, PromptInjectionModeSystemAppend} {
				orig := []byte(raw)
				out, ok := InjectGroupPromptGemini(orig, mode, "ADMIN")
				require.False(t, ok)
				require.Equal(t, orig, out)
			}
			usr, ok := InjectGroupPromptGemini([]byte(raw), PromptInjectionModeUserPrepend, "USER_RULE")
			require.True(t, ok)
			require.Equal(t, "USER_RULE", gjson.GetBytes(usr, "contents.0.parts.0.text").String())
			require.Equal(t, "hi", gjson.GetBytes(usr, "contents.0.parts.1.text").String())
		}
	})

	t.Run("coexists with antigravity identity patch at parts[0]", func(t *testing.T) {
		raw := []byte(`{"systemInstruction":{"parts":[{"text":"user sys"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
		patched, err := injectIdentityPatchToGeminiRequest(raw)
		require.NoError(t, err)
		idCount := antigravityGeminiIdentityPartCount(patched)
		require.Equal(t, 1, idCount)

		out, ok := InjectGroupPromptGeminiAfter(patched, PromptInjectionModeSystemPrepend, "ADMIN", idCount)
		require.True(t, ok)
		require.Contains(t, gjson.GetBytes(out, "systemInstruction.parts.0.text").String(), "You are Antigravity")
		require.Equal(t, "ADMIN", gjson.GetBytes(out, "systemInstruction.parts.1.text").String())
		require.Equal(t, "user sys", gjson.GetBytes(out, "systemInstruction.parts.2.text").String())
	})

	t.Run("user prepend/append supports omitted role and preserves thought and thoughtSignature", func(t *testing.T) {
		raw := []byte(`{"contents":[
			{"role":"user","parts":[{"text":"first"}]},
			{"role":"model","parts":[
				{"text":"internal","thought":true,"thoughtSignature":"sig-xyz"},
				{"functionCall":{"name":"ping","args":{}},"thoughtSignature":"sig-fc"}
			]},
			{"parts":[{"text":"latest omitted role"}]}
		]}`)
		modelOrig := gjson.GetBytes(raw, "contents.1").Raw

		pre, ok := InjectGroupPromptGemini(raw, PromptInjectionModeUserPrepend, "PRE")
		require.True(t, ok)
		require.Equal(t, modelOrig, gjson.GetBytes(pre, "contents.1").Raw)
		require.Equal(t, "PRE", gjson.GetBytes(pre, "contents.2.parts.0.text").String())
		require.Equal(t, "latest omitted role", gjson.GetBytes(pre, "contents.2.parts.1.text").String())

		app, ok := InjectGroupPromptGemini(raw, PromptInjectionModeUserAppend, "APP")
		require.True(t, ok)
		require.Equal(t, modelOrig, gjson.GetBytes(app, "contents.1").Raw)
		require.Equal(t, "latest omitted role", gjson.GetBytes(app, "contents.2.parts.0.text").String())
		require.Equal(t, "APP", gjson.GetBytes(app, "contents.2.parts.1.text").String())

		modelOnly := []byte(`{"contents":[{"role":"model","parts":[{"text":"only model"}]}]}`)
		same, ok := InjectGroupPromptGemini(modelOnly, PromptInjectionModeUserAppend, "APP")
		require.False(t, ok)
		require.Equal(t, modelOnly, same)
	})

	t.Run("user prepend/append skips non-object items and functionResponse turns", func(t *testing.T) {
		camelRaw := []byte(`{"contents":[
			{"role":"user","parts":[{"text":"run tool"}]},
			{"role":"model","parts":[{"functionCall":{"name":"ping","args":{}}}]},
			{"role":"user","parts":[{"functionResponse":{"name":"ping","response":{"ok":true}}}]},
			null,
			"malformed"
		]}`)
		frOrig := gjson.GetBytes(camelRaw, "contents.2").Raw
		outCamel, ok := InjectGroupPromptGemini(camelRaw, PromptInjectionModeUserAppend, "APP")
		require.True(t, ok)
		require.Equal(t, "run tool", gjson.GetBytes(outCamel, "contents.0.parts.0.text").String())
		require.Equal(t, "APP", gjson.GetBytes(outCamel, "contents.0.parts.1.text").String())
		require.Equal(t, frOrig, gjson.GetBytes(outCamel, "contents.2").Raw)

		snakeRaw := []byte(`{"contents":[
			{"role":"user","parts":[{"text":"run snake"}]},
			{"role":"model","parts":[{"function_call":{"name":"ping","args":{}}}]},
			{"parts":[{"function_response":{"name":"ping","response":{"ok":true}}}]}
		]}`)
		frSnakeOrig := gjson.GetBytes(snakeRaw, "contents.2").Raw
		outSnake, ok := InjectGroupPromptGemini(snakeRaw, PromptInjectionModeUserPrepend, "PRE")
		require.True(t, ok)
		require.Equal(t, "PRE", gjson.GetBytes(outSnake, "contents.0.parts.0.text").String())
		require.Equal(t, "run snake", gjson.GetBytes(outSnake, "contents.0.parts.1.text").String())
		require.Equal(t, frSnakeOrig, gjson.GetBytes(outSnake, "contents.2").Raw)

		onlyFR := []byte(`{"contents":[
			{"role":"model","parts":[{"functionCall":{"name":"ping","args":{}}}]},
			{"role":"user","parts":[{"functionResponse":{"name":"ping","response":{"ok":true}}}]}
		]}`)
		same, ok := InjectGroupPromptGemini(onlyFR, PromptInjectionModeUserPrepend, "PRE")
		require.False(t, ok)
		require.Equal(t, onlyFR, same)

		onlyNonObj := []byte(`{"contents":[null,"bad",123]}`)
		same2, ok := InjectGroupPromptGemini(onlyNonObj, PromptInjectionModeUserAppend, "APP")
		require.False(t, ok)
		require.Equal(t, onlyNonObj, same2)
	})
}
