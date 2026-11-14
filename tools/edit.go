package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/edit.ts：
//
//	NewEditTool          ← createEditToolDefinition / createEditTool
//	EditPrompt           ← editToolSystemPromptContribution
//	prepareEditArguments ← prepareEditArguments（兼容几种"不标准"的参数写法）
//	validateEditInput    ← validateEditInput
//
// 匹配和替换的细节在 edit_diff.go。这里是外层的流程：
// 解析路径 → 排队（同一文件的修改串行）→ 检查文件 → 读 → 去 BOM → 换成 LF → 匹配替换 → 算 diff
// → 套回原来的换行风格、加回 BOM → 写回。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
)

// EditPrompt 是 edit 在 system prompt 里的说明和准则。
var EditPrompt = PromptContribution{
	Snippet: "Make precise file edits with exact text replacement, including multiple disjoint edits in one call",
	Guidelines: []string{
		"Use edit for targeted changes. Batch changes to one file in a single call.",
		"Each edits[].oldText must exactly and uniquely match the original file. Keep matches short and non-overlapping; merge nearby changes without including large unchanged regions.",
	},
}

var editSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Path to the file to edit (relative or absolute)"},
    "edits": {
      "type": "array",
      "description": "One or more targeted replacements. Each edit is matched against the original file, not incrementally. Do not include overlapping or nested edits. If two changes touch the same block or nearby lines, merge them into one edit instead.",
      "items": {
        "type": "object",
        "properties": {
          "oldText": {"type": "string", "description": "Exact text for one targeted replacement. It must be unique in the original file and must not overlap with any other edits[].oldText in the same call."},
          "newText": {"type": "string", "description": "Replacement text for this targeted edit."}
        },
        "required": ["oldText", "newText"]
      }
    }
  },
  "required": ["path", "edits"]
}`)

// NewEditTool 创建 edit 工具。
func NewEditTool(e env.Env) *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name: "edit",
			Description: "Edit a single file using exact text replacement. Every edits[].oldText must match a unique, non-overlapping region of the original file. " +
				"If two changes affect the same block or nearby lines, merge them into one edit instead of emitting overlapping edits. " +
				"Do not include large unchanged regions just to connect distant changes.",
			Parameters: editSchema,
		},
		Label:            "edit",
		PrepareArguments: prepareEditArguments,
		Execute: func(ctx context.Context, _ string, args json.RawMessage, _ agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p struct {
				Path  string `json:"path"`
				Edits []Edit `json:"edits"`
			}
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			if len(p.Edits) == 0 {
				return agent.ToolResult{}, errors.New("Edit tool input is invalid. edits must contain at least one replacement.")
			}
			return executeEdit(ctx, e, p.Path, p.Edits)
		},
	}
}

func executeEdit(ctx context.Context, e env.Env, path string, edits []Edit) (agent.ToolResult, error) {
	abs := resolveToCwd(e, path)
	return withFileMutationQueue(abs, func() (agent.ToolResult, error) {
		if ctx.Err() != nil {
			return agent.ToolResult{}, errAborted
		}
		info, err := e.Stat(ctx, abs)
		if err == nil && info.IsDir() {
			err = errors.New("EISDIR")
		}
		if err != nil {
			if ctx.Err() != nil {
				return agent.ToolResult{}, errAborted
			}
			code := err.Error()
			if errors.Is(err, fs.ErrNotExist) {
				code = "ENOENT" // 和 pi（Node 的错误码）一样
			}
			return agent.ToolResult{}, fmt.Errorf("Could not edit file: %s. Error code: %s.", path, code)
		}

		raw, err := e.ReadFile(ctx, abs)
		if err != nil {
			return agent.ToolResult{}, err
		}
		if ctx.Err() != nil {
			return agent.ToolResult{}, errAborted
		}

		bom, content := splitBom(string(raw))
		normalized := normalizeToLF(content)
		applied, err := applyEditsToNormalizedContent(normalized, edits, path)
		if err != nil {
			return agent.ToolResult{}, err
		}
		details := generateEditDiff(path, applied.baseContent, applied.newContent)
		if ctx.Err() != nil {
			return agent.ToolResult{}, errAborted
		}

		// 原文本来就全是 LF：新文本可以直接用。否则把替换套回原文，保留每一行原来的换行符。
		final := applied.newContent
		if content != normalized {
			final = applyReplacementsToOriginal(content, applied.replacements)
		}
		if err := e.WriteFile(ctx, abs, []byte(bom+final)); err != nil {
			return agent.ToolResult{}, err
		}
		if ctx.Err() != nil {
			return agent.ToolResult{}, errAborted
		}
		return agent.ToolResult{
			Content: []ai.Content{ai.TextContent{Text: fmt.Sprintf("Successfully replaced %d block(s) in %s.", len(edits), path)}},
			Details: details,
		}, nil
	})
}

// prepareEditArguments 在校验之前把几种常见的"不标准"写法改成标准形状：
//   - edits 写成了 JSON 字符串："[{...}]" 或 "{...}"；
//   - edits 是单个对象而不是数组；
//   - 旧版参数：顶层直接给 oldText / newText（追加到 edits 末尾）。
//
// 这些都是真实模型会犯的错。与其让校验失败、模型再试一次，不如直接修好。
func prepareEditArguments(raw json.RawMessage) json.RawMessage {
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return raw // 不是对象：原样交给校验，让它报错
	}
	isSingle := func(v any) bool {
		m, ok := v.(map[string]any)
		if !ok {
			return false
		}
		_, a := m["oldText"].(string)
		_, b := m["newText"].(string)
		return a && b
	}

	switch edits := args["edits"].(type) {
	case string:
		var parsed any
		if json.Unmarshal([]byte(edits), &parsed) == nil {
			if list, ok := parsed.([]any); ok {
				args["edits"] = list
			} else if isSingle(parsed) {
				args["edits"] = []any{parsed}
			}
		}
	case map[string]any:
		if isSingle(edits) {
			args["edits"] = []any{edits}
		}
	}

	if isSingle(args) {
		list, _ := args["edits"].([]any)
		list = append(list, map[string]any{"oldText": args["oldText"], "newText": args["newText"]})
		args["edits"] = list
		delete(args, "oldText")
		delete(args, "newText")
	}

	out, err := json.Marshal(args)
	if err != nil {
		return raw
	}
	return out
}
