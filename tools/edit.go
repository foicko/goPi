package tools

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

func NewEditTool(e env.Env) *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name: "edit",
			Description: "Edit a single file using exact text replacement. Every edits[].oldText must match a unique, non-overlapping region of the original file. " +
				"If two changes affect the same block or nearby lines, merge them into one edit instead of emitting overlapping edits. " +
				"Do not include large unchanged regions just to connect distant changes.",
			Parameters: editSchema,
		},
		ExecutionMode:    agent.ToolExecutionSequential,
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
				code = "ENOENT"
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

		final := applied.newContent
		if content != normalized {
			final = applyReplacementsToOriginal(content, applied.replacements)
		}
		if local, ok := e.(*env.Local); ok {
			err = local.ReplaceIfUnchanged(ctx, abs, []byte(bom+final), raw)
		} else {
			var current []byte
			current, err = e.ReadFile(ctx, abs)
			if err == nil && string(current) != string(raw) {
				err = errors.New("file changed during edit; read it again before retrying")
			}
			if err == nil {
				err = commitFile(ctx, e, abs, []byte(bom+final))
			}
		}
		if err != nil {
			return agent.ToolResult{}, err
		}
		return agent.ToolResult{
			Content: []ai.Content{ai.TextContent{Text: fmt.Sprintf("Successfully replaced %d block(s) in %s.", len(edits), path)}},
			Details: details,
		}, nil
	})
}

func prepareEditArguments(raw json.RawMessage) json.RawMessage {
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return raw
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
