package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const groupPromptInjectionSeparator = "\n\n"

type groupPromptTypedTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type groupPromptGeminiTextPart struct {
	Text string `json:"text"`
}

type groupPromptRoleMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func activeGroupPromptInjectionFromContext(c *gin.Context) (mode, content string, ok bool) {
	if c == nil {
		return "", "", false
	}
	apiKey := getAPIKeyFromContext(c)
	if apiKey == nil || apiKey.Group == nil {
		return "", "", false
	}
	return apiKey.Group.ActivePromptInjection()
}

func isValidJSONObjectBytes(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' && gjson.ValidBytes(trimmed)
}

func joinGroupPromptText(existing, prompt string, prepend bool) string {
	if strings.TrimSpace(existing) == "" {
		return prompt
	}
	if prepend {
		return prompt + groupPromptInjectionSeparator + existing
	}
	return existing + groupPromptInjectionSeparator + prompt
}

// cloneAndSetJSONValue clones body before calling sjson so caller bytes are
// never mutated or aliased by the returned slice.
func cloneAndSetJSONValue(body []byte, path string, value any) ([]byte, bool) {
	copied := bytes.Clone(body)
	next, err := sjson.SetBytes(copied, path, value)
	if err != nil {
		return body, false
	}
	return next, true
}

// cloneAndSetJSONRaw clones body before calling sjson so caller bytes are
// never mutated or aliased by the returned slice.
func cloneAndSetJSONRaw(body []byte, path string, raw []byte) ([]byte, bool) {
	copied := bytes.Clone(body)
	next, err := sjson.SetRawBytes(copied, path, raw)
	if err != nil {
		return body, false
	}
	return next, true
}

func marshalGroupPromptJSON(v any) ([]byte, bool) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, false
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), true
}

func marshalTypedTextBlock(blockType, text string) ([]byte, bool) {
	return marshalGroupPromptJSON(groupPromptTypedTextBlock{
		Type: blockType,
		Text: text,
	})
}

func marshalGeminiTextPart(text string) ([]byte, bool) {
	return marshalGroupPromptJSON(groupPromptGeminiTextPart{Text: text})
}

func marshalOpenAIRoleContentMessage(role, content string) ([]byte, bool) {
	return marshalGroupPromptJSON(groupPromptRoleMessage{
		Role:    role,
		Content: content,
	})
}

func collectRawJSONArray(arr gjson.Result) [][]byte {
	var items [][]byte
	arr.ForEach(func(_, item gjson.Result) bool {
		items = append(items, []byte(item.Raw))
		return true
	})
	return items
}

func insertRawJSONAt(items [][]byte, idx int, elem []byte) [][]byte {
	if idx < 0 {
		idx = 0
	}
	if idx > len(items) {
		idx = len(items)
	}
	out := make([][]byte, 0, len(items)+1)
	out = append(out, items[:idx]...)
	out = append(out, elem)
	out = append(out, items[idx:]...)
	return out
}

func injectIntoMessageContentField(
	body []byte,
	path string,
	contentField gjson.Result,
	blockType string,
	prompt string,
	isPrepend bool,
) ([]byte, bool) {
	switch {
	case !contentField.Exists() || contentField.Type == gjson.Null:
		return cloneAndSetJSONValue(body, path, prompt)
	case contentField.Type == gjson.String:
		return cloneAndSetJSONValue(body, path, joinGroupPromptText(contentField.String(), prompt, isPrepend))
	case contentField.IsArray():
		blockRaw, ok := marshalTypedTextBlock(blockType, prompt)
		if !ok {
			return body, false
		}
		rawItems := collectRawJSONArray(contentField)
		if isPrepend {
			rawItems = insertRawJSONAt(rawItems, 0, blockRaw)
		} else {
			rawItems = append(rawItems, blockRaw)
		}
		return cloneAndSetJSONRaw(body, path, buildJSONArrayRaw(rawItems))
	default:
		return body, false
	}
}

func isAnthropicProtectedSystemText(s string) bool {
	return strings.HasPrefix(s, claudeCodeBillingHeaderPrefix) || hasClaudeCodePrefix(s)
}

func isAnthropicProtectedSystemBlock(block gjson.Result) bool {
	if !block.IsObject() {
		return false
	}
	text := block.Get("text")
	if text.Type != gjson.String {
		return false
	}
	return isAnthropicProtectedSystemText(text.String())
}

func isAnthropicPureToolResultUserMessage(msg gjson.Result) bool {
	content := msg.Get("content")
	if !content.IsArray() {
		return false
	}
	blockCount := 0
	allToolResult := true
	content.ForEach(func(_, block gjson.Result) bool {
		blockCount++
		if !block.IsObject() || block.Get("type").String() != "tool_result" {
			allToolResult = false
			return false
		}
		return true
	})
	return blockCount > 0 && allToolResult
}

func injectIntoAnthropicUserContentField(
	body []byte,
	path string,
	contentField gjson.Result,
	prompt string,
	isPrepend bool,
) ([]byte, bool) {
	if !contentField.IsArray() {
		return injectIntoMessageContentField(body, path, contentField, "text", prompt, isPrepend)
	}
	blockRaw, ok := marshalTypedTextBlock("text", prompt)
	if !ok {
		return body, false
	}
	rawItems := collectRawJSONArray(contentField)
	if isPrepend {
		// Anthropic requires all tool_result blocks to precede any text blocks
		// in a user turn; insert after the last tool_result block.
		insertIdx := 0
		idx := 0
		contentField.ForEach(func(_, block gjson.Result) bool {
			if block.IsObject() && block.Get("type").String() == "tool_result" {
				insertIdx = idx + 1
			}
			idx++
			return true
		})
		rawItems = insertRawJSONAt(rawItems, insertIdx, blockRaw)
	} else {
		rawItems = append(rawItems, blockRaw)
	}
	return cloneAndSetJSONRaw(body, path, buildJSONArrayRaw(rawItems))
}

// InjectGroupPromptAnthropic applies group prompt injection to an Anthropic Messages
// JSON payload without mutating body. Returns (body, false) when inactive or invalid.
func InjectGroupPromptAnthropic(body []byte, mode, content string) ([]byte, bool) {
	return InjectGroupPromptAnthropicAfter(body, mode, content, 0)
}

// InjectGroupPromptAnthropicAfter behaves like InjectGroupPromptAnthropic, and when
// mode is system_prepend on a block-array system field, guarantees insertion at or
// after minSystemIndex (in addition to skipping leading billing attribution and
// Claude Code identity blocks). Inserted blocks never include cache_control.
func InjectGroupPromptAnthropicAfter(body []byte, mode, content string, minSystemIndex int) ([]byte, bool) {
	if strings.TrimSpace(content) == "" || !IsValidPromptInjectionMode(mode) || !isValidJSONObjectBytes(body) {
		return body, false
	}

	switch mode {
	case PromptInjectionModeSystemPrepend, PromptInjectionModeSystemAppend:
		isPrepend := mode == PromptInjectionModeSystemPrepend
		sys := gjson.GetBytes(body, "system")
		switch {
		case !sys.Exists() || sys.Type == gjson.Null:
			return cloneAndSetJSONValue(body, "system", content)
		case sys.Type == gjson.String:
			existing := sys.String()
			if isPrepend && isAnthropicProtectedSystemText(existing) {
				return cloneAndSetJSONValue(body, "system", joinGroupPromptText(existing, content, false))
			}
			return cloneAndSetJSONValue(body, "system", joinGroupPromptText(existing, content, isPrepend))
		case sys.IsArray():
			blockRaw, ok := marshalTypedTextBlock("text", content)
			if !ok {
				return body, false
			}
			rawItems := collectRawJSONArray(sys)
			if isPrepend {
				insertIdx := 0
				sys.ForEach(func(_, item gjson.Result) bool {
					if isAnthropicProtectedSystemBlock(item) {
						insertIdx++
						return true
					}
					return false
				})
				if minSystemIndex > insertIdx {
					insertIdx = minSystemIndex
				}
				rawItems = insertRawJSONAt(rawItems, insertIdx, blockRaw)
			} else {
				rawItems = append(rawItems, blockRaw)
			}
			return cloneAndSetJSONRaw(body, "system", buildJSONArrayRaw(rawItems))
		default:
			return body, false
		}

	case PromptInjectionModeUserPrepend, PromptInjectionModeUserAppend:
		isPrepend := mode == PromptInjectionModeUserPrepend
		msgs := gjson.GetBytes(body, "messages")
		if !msgs.IsArray() {
			return body, false
		}
		lastUserIdx := -1
		var lastUser gjson.Result
		idx := 0
		msgs.ForEach(func(_, msg gjson.Result) bool {
			if msg.IsObject() && msg.Get("role").String() == "user" && !isAnthropicPureToolResultUserMessage(msg) {
				lastUserIdx = idx
				lastUser = msg
			}
			idx++
			return true
		})
		if lastUserIdx < 0 {
			return body, false
		}
		return injectIntoAnthropicUserContentField(
			body,
			fmt.Sprintf("messages.%d.content", lastUserIdx),
			lastUser.Get("content"),
			content,
			isPrepend,
		)
	default:
		return body, false
	}
}

// InjectGroupPromptOpenAIChat applies group prompt injection to an OpenAI Chat
// Completions JSON payload without mutating body. Cursor Responses-shaped payloads
// (no messages field, input field present) are delegated to InjectGroupPromptOpenAIResponses.
func InjectGroupPromptOpenAIChat(body []byte, mode, content string) ([]byte, bool) {
	if strings.TrimSpace(content) == "" || !IsValidPromptInjectionMode(mode) || !isValidJSONObjectBytes(body) {
		return body, false
	}

	if !gjson.GetBytes(body, "messages").Exists() && gjson.GetBytes(body, "input").Exists() {
		return InjectGroupPromptOpenAIResponses(body, mode, content)
	}

	msgs := gjson.GetBytes(body, "messages")
	if !msgs.IsArray() {
		return body, false
	}

	switch mode {
	case PromptInjectionModeSystemPrepend, PromptInjectionModeSystemAppend:
		isPrepend := mode == PromptInjectionModeSystemPrepend
		firstIdx, lastIdx := -1, -1
		var firstMsg, lastMsg gjson.Result
		idx := 0
		msgs.ForEach(func(_, msg gjson.Result) bool {
			role := msg.Get("role").String()
			if role != "system" && role != "developer" {
				return false
			}
			// Kimi allows role:"system" messages carrying tools without content;
			// skip merging content into those to avoid breaking schema validation.
			toolsField := msg.Get("tools")
			if !toolsField.Exists() || toolsField.Type == gjson.Null {
				if firstIdx < 0 {
					firstIdx = idx
					firstMsg = msg
				}
				lastIdx = idx
				lastMsg = msg
			}
			idx++
			return true
		})
		targetIdx, targetMsg := lastIdx, lastMsg
		if isPrepend {
			targetIdx, targetMsg = firstIdx, firstMsg
		}
		if targetIdx >= 0 {
			if next, ok := injectIntoMessageContentField(
				body,
				fmt.Sprintf("messages.%d.content", targetIdx),
				targetMsg.Get("content"),
				"text",
				content,
				isPrepend,
			); ok {
				return next, true
			}
		}
		msgRaw, ok := marshalOpenAIRoleContentMessage("system", content)
		if !ok {
			return body, false
		}
		rawItems := insertRawJSONAt(collectRawJSONArray(msgs), 0, msgRaw)
		return cloneAndSetJSONRaw(body, "messages", buildJSONArrayRaw(rawItems))

	case PromptInjectionModeUserPrepend, PromptInjectionModeUserAppend:
		isPrepend := mode == PromptInjectionModeUserPrepend
		lastUserIdx := -1
		var lastUser gjson.Result
		idx := 0
		msgs.ForEach(func(_, msg gjson.Result) bool {
			if msg.IsObject() && msg.Get("role").String() == "user" {
				lastUserIdx = idx
				lastUser = msg
			}
			idx++
			return true
		})
		if lastUserIdx < 0 {
			return body, false
		}
		return injectIntoMessageContentField(
			body,
			fmt.Sprintf("messages.%d.content", lastUserIdx),
			lastUser.Get("content"),
			"text",
			content,
			isPrepend,
		)

	default:
		return body, false
	}
}

// InjectGroupPromptOpenAIResponses applies group prompt injection to an OpenAI
// Responses API JSON payload (HTTP or WebSocket response.create frame) without mutating body.
func InjectGroupPromptOpenAIResponses(body []byte, mode, content string) ([]byte, bool) {
	if strings.TrimSpace(content) == "" || !IsValidPromptInjectionMode(mode) || !isValidJSONObjectBytes(body) {
		return body, false
	}

	switch mode {
	case PromptInjectionModeSystemPrepend, PromptInjectionModeSystemAppend:
		isPrepend := mode == PromptInjectionModeSystemPrepend
		inst := gjson.GetBytes(body, "instructions")
		switch {
		case !inst.Exists() || inst.Type == gjson.Null:
			return cloneAndSetJSONValue(body, "instructions", content)
		case inst.Type == gjson.String:
			return cloneAndSetJSONValue(body, "instructions", joinGroupPromptText(inst.String(), content, isPrepend))
		default:
			return body, false
		}

	case PromptInjectionModeUserPrepend, PromptInjectionModeUserAppend:
		isPrepend := mode == PromptInjectionModeUserPrepend
		inp := gjson.GetBytes(body, "input")
		switch {
		case inp.Type == gjson.String:
			return cloneAndSetJSONValue(body, "input", joinGroupPromptText(inp.String(), content, isPrepend))
		case inp.IsArray():
			lastUserIdx := -1
			var lastUser gjson.Result
			idx := 0
			inp.ForEach(func(_, item gjson.Result) bool {
				if item.IsObject() && item.Get("role").String() == "user" {
					lastUserIdx = idx
					lastUser = item
				}
				idx++
				return true
			})
			if lastUserIdx < 0 {
				return body, false
			}
			return injectIntoMessageContentField(
				body,
				fmt.Sprintf("input.%d.content", lastUserIdx),
				lastUser.Get("content"),
				"input_text",
				content,
				isPrepend,
			)
		default:
			return body, false
		}

	default:
		return body, false
	}
}

func geminiBodyHasCachedContent(body []byte) bool {
	for _, path := range []string{
		"cachedContent",
		"cached_content",
		"generateContentRequest.cachedContent",
		"generateContentRequest.cached_content",
	} {
		v := gjson.GetBytes(body, path)
		if v.Exists() && v.Type == gjson.String && strings.TrimSpace(v.String()) != "" {
			return true
		}
	}
	return false
}

func detectGeminiSystemInstructionKey(body []byte) string {
	camel := gjson.GetBytes(body, "systemInstruction")
	snake := gjson.GetBytes(body, "system_instruction")
	if !camel.Exists() && snake.Exists() {
		return "system_instruction"
	}
	return "systemInstruction"
}

func antigravityGeminiIdentityPartCount(body []byte) int {
	sysKey := detectGeminiSystemInstructionKey(body)
	parts := gjson.GetBytes(body, sysKey+".parts")
	if !parts.IsArray() {
		return 0
	}
	count := 0
	parts.ForEach(func(_, part gjson.Result) bool {
		text := part.Get("text")
		if text.Type == gjson.String && strings.Contains(text.String(), "You are Antigravity") {
			count++
			return true
		}
		return false
	})
	return count
}

func isGeminiFunctionResponseContent(item gjson.Result) bool {
	parts := item.Get("parts")
	if !parts.IsArray() {
		return false
	}
	hasFuncResp := false
	parts.ForEach(func(_, part gjson.Result) bool {
		if !part.IsObject() {
			return true
		}
		frCamel := part.Get("functionResponse")
		frSnake := part.Get("function_response")
		if (frCamel.Exists() && frCamel.Type != gjson.Null) ||
			(frSnake.Exists() && frSnake.Type != gjson.Null) {
			hasFuncResp = true
			return false
		}
		return true
	})
	return hasFuncResp
}

// InjectGroupPromptGemini applies group prompt injection to a Gemini native
// generateContent JSON payload without mutating body. For system modes, requests
// referencing cachedContent are skipped to avoid upstream 400 INVALID_ARGUMENT,
// and whichever of systemInstruction / system_instruction already exists is reused.
func InjectGroupPromptGemini(body []byte, mode, content string) ([]byte, bool) {
	return InjectGroupPromptGeminiAfter(body, mode, content, 0)
}

// InjectGroupPromptGeminiAfter behaves like InjectGroupPromptGemini, inserting
// system_prepend parts at or after minSystemPartIndex (e.g. after Antigravity's
// leading identity patch part).
func InjectGroupPromptGeminiAfter(body []byte, mode, content string, minSystemPartIndex int) ([]byte, bool) {
	if strings.TrimSpace(content) == "" || !IsValidPromptInjectionMode(mode) || !isValidJSONObjectBytes(body) {
		return body, false
	}

	switch mode {
	case PromptInjectionModeSystemPrepend, PromptInjectionModeSystemAppend:
		if geminiBodyHasCachedContent(body) {
			return body, false
		}
		isPrepend := mode == PromptInjectionModeSystemPrepend
		sysKey := detectGeminiSystemInstructionKey(body)
		partRaw, ok := marshalGeminiTextPart(content)
		if !ok {
			return body, false
		}
		existing := gjson.GetBytes(body, sysKey)
		switch {
		case !existing.Exists() || existing.Type == gjson.Null:
			objRaw := make([]byte, 0, len(partRaw)+12)
			objRaw = append(objRaw, `{"parts":[`...)
			objRaw = append(objRaw, partRaw...)
			objRaw = append(objRaw, `]}`...)
			return cloneAndSetJSONRaw(body, sysKey, objRaw)
		case existing.IsObject():
			parts := existing.Get("parts")
			switch {
			case !parts.Exists() || parts.Type == gjson.Null:
				return cloneAndSetJSONRaw(body, sysKey+".parts", buildJSONArrayRaw([][]byte{partRaw}))
			case parts.IsArray():
				rawParts := collectRawJSONArray(parts)
				if isPrepend {
					rawParts = insertRawJSONAt(rawParts, minSystemPartIndex, partRaw)
				} else {
					rawParts = append(rawParts, partRaw)
				}
				return cloneAndSetJSONRaw(body, sysKey+".parts", buildJSONArrayRaw(rawParts))
			default:
				return body, false
			}
		default:
			return body, false
		}

	case PromptInjectionModeUserPrepend, PromptInjectionModeUserAppend:
		isPrepend := mode == PromptInjectionModeUserPrepend
		contents := gjson.GetBytes(body, "contents")
		if !contents.IsArray() {
			return body, false
		}
		lastUserIdx := -1
		var lastUser gjson.Result
		idx := 0
		contents.ForEach(func(_, item gjson.Result) bool {
			if item.IsObject() {
				role := item.Get("role")
				isUserRole := !role.Exists() || role.Type == gjson.Null || strings.TrimSpace(role.String()) == "" || role.String() == "user"
				if isUserRole && !isGeminiFunctionResponseContent(item) {
					lastUserIdx = idx
					lastUser = item
				}
			}
			idx++
			return true
		})
		if lastUserIdx < 0 {
			return body, false
		}
		partRaw, ok := marshalGeminiTextPart(content)
		if !ok {
			return body, false
		}
		parts := lastUser.Get("parts")
		partsPath := fmt.Sprintf("contents.%d.parts", lastUserIdx)
		switch {
		case !parts.Exists() || parts.Type == gjson.Null:
			return cloneAndSetJSONRaw(body, partsPath, buildJSONArrayRaw([][]byte{partRaw}))
		case parts.IsArray():
			rawParts := collectRawJSONArray(parts)
			if isPrepend {
				rawParts = insertRawJSONAt(rawParts, 0, partRaw)
			} else {
				rawParts = append(rawParts, partRaw)
			}
			return cloneAndSetJSONRaw(body, partsPath, buildJSONArrayRaw(rawParts))
		default:
			return body, false
		}

	default:
		return body, false
	}
}

func injectGroupPromptAnthropicFromContext(c *gin.Context, body []byte, minSystemIndex int) ([]byte, bool) {
	mode, content, ok := activeGroupPromptInjectionFromContext(c)
	if !ok {
		return body, false
	}
	return InjectGroupPromptAnthropicAfter(body, mode, content, minSystemIndex)
}

func injectGroupPromptOpenAIChatFromContext(c *gin.Context, body []byte) ([]byte, bool) {
	mode, content, ok := activeGroupPromptInjectionFromContext(c)
	if !ok {
		return body, false
	}
	return InjectGroupPromptOpenAIChat(body, mode, content)
}

func injectGroupPromptOpenAIResponsesFromContext(c *gin.Context, body []byte) ([]byte, bool) {
	mode, content, ok := activeGroupPromptInjectionFromContext(c)
	if !ok {
		return body, false
	}
	return InjectGroupPromptOpenAIResponses(body, mode, content)
}

func injectGroupPromptGeminiFromContext(c *gin.Context, body []byte, minSystemPartIndex int) ([]byte, bool) {
	mode, content, ok := activeGroupPromptInjectionFromContext(c)
	if !ok {
		return body, false
	}
	return InjectGroupPromptGeminiAfter(body, mode, content, minSystemPartIndex)
}

// computeOpenAIResponsesInstructionsEchoRestore compares the client's original
// instructions field with the outbound upstream payload's instructions field.
// It returns "" when identical (no restore needed), "null" when the client
// omitted instructions, or the compacted raw JSON value from clientBody.
func computeOpenAIResponsesInstructionsEchoRestore(clientBody, upstreamBody []byte) string {
	clientRaw := ""
	if value := gjson.GetBytes(clientBody, "instructions"); value.Exists() {
		clientRaw = compactOpenAIResponsesInstructionsRaw(value.Raw)
	}
	upstreamRaw := ""
	if value := gjson.GetBytes(upstreamBody, "instructions"); value.Exists() {
		upstreamRaw = value.Raw
	}
	if openAIResponsesInstructionsRawEqual(clientRaw, upstreamRaw) {
		return ""
	}
	if clientRaw == "" {
		return "null"
	}
	return clientRaw
}
