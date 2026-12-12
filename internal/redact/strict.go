package redact

import "fmt"

// Strict redaction is allowlist-based so fields added by future Claude Code versions are
// dropped by default. Only these line types are kept…
var strictTypes = map[string]bool{"user": true, "assistant": true, "attachment": true, "system": true, "ai-title": true, "custom-title": true, "summary": true}

// …with only these top-level fields (message, content, attachment and toolUseResult are
// rebuilt below).
var strictKeys = map[string]bool{
	"type": true, "uuid": true, "parentUuid": true, "timestamp": true, "sessionId": true, "agentId": true,
	"isSidechain": true, "isMeta": true, "isCompactSummary": true, "isApiErrorMessage": true, "cwd": true,
	"gitBranch": true, "version": true, "entrypoint": true, "subtype": true, "userType": true,
	"aiTitle": true, "customTitle": true, "summary": true, "requestId": true,
}

var strictMessageKeys = map[string]bool{"id": true, "role": true, "model": true, "usage": true, "stop_reason": true, "type": true}

// Tool input keys kept when tool input is redacted: enough to attribute skills, agents and memory files.
var keptInputKeys = map[string]bool{"skill": true, "subagent_type": true, "description": true, "model": true, "run_in_background": true, "file_path": true}

// strictLine keeps the metrics-only allowlist of one line (whose type is in strictTypes).
func strictLine(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		if strictKeys[k] {
			out[k] = v
		}
	}
	if c, ok := m["content"].(string); ok {
		out["content"] = placeholder(c)
	}
	if att, ok := m["attachment"].(map[string]any); ok {
		out["attachment"] = map[string]any{"type": att["type"]}
	}
	// Keep the subagent id an Agent call returned, so agents stay linked.
	if tur, ok := m["toolUseResult"].(map[string]any); ok && tur["agentId"] != nil {
		out["toolUseResult"] = map[string]any{"agentId": tur["agentId"]}
	}
	msg, ok := m["message"].(map[string]any)
	if !ok {
		return out
	}
	rm := map[string]any{}
	for k, v := range msg {
		if strictMessageKeys[k] {
			rm[k] = v
		}
	}
	out["message"] = rm
	switch c := msg["content"].(type) {
	case string:
		rm["content"] = placeholder(c)
	case []any:
		blocks := make([]any, 0, len(c))
		for _, raw := range c {
			b, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			kept := map[string]any{}
			for _, k := range []string{"type", "id", "name", "tool_use_id", "is_error"} {
				if v, ok := b[k]; ok {
					kept[k] = v
				}
			}
			switch b["type"] {
			case "text":
				kept["text"] = placeholder(fmt.Sprint(b["text"]))
			case "thinking":
				kept["thinking"] = ""
			case "tool_use", "server_tool_use":
				in := map[string]any{}
				if src, ok := b["input"].(map[string]any); ok {
					for k, v := range src {
						if keptInputKeys[k] {
							in[k] = v
						}
					}
				}
				kept["input"] = in
			case "tool_result":
				kept["content"] = placeholder(compactJSON(b["content"]))
			}
			blocks = append(blocks, kept)
		}
		rm["content"] = blocks
	}
	return out
}
