package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func ValidateToolCall(tools []Tool, call ToolCall) (Tool, json.RawMessage, error) {
	for _, t := range tools {
		if t.Name == call.Name {
			args, err := ValidateToolArguments(t, call)
			return t, args, err
		}
	}
	return Tool{}, nil, fmt.Errorf("Tool %q not found", call.Name)
}

func ValidateToolArguments(tool Tool, call ToolCall) (json.RawMessage, error) {
	if call.ArgumentsError != "" {
		return nil, fmt.Errorf("Invalid arguments for tool %q: %s", call.Name, call.ArgumentsError)
	}
	raw := call.Arguments
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage("{}")
	}
	if len(tool.Parameters) == 0 {
		return raw, nil
	}

	schemaDoc, sch, err := compileSchema(tool.Parameters)
	if err != nil {
		return nil, fmt.Errorf("tool %q has an invalid parameter schema: %w", tool.Name, err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("Invalid arguments for tool %q: %v\n\nReceived arguments:\n%s", call.Name, err, raw)
	}
	inst = coerce(inst, schemaDoc)

	if err := sch.Validate(inst); err != nil {
		return nil, fmt.Errorf("Validation failed for tool %q:\n%s\n\nReceived arguments:\n%s",
			call.Name, formatValidationError(err), indentJSON(raw))
	}
	out, err := json.Marshal(inst)
	if err != nil {
		return nil, err
	}
	return out, nil
}

var schemaCache sync.Map // string(schema) → *compiledSchema

type compiledSchema struct {
	doc any
	sch *jsonschema.Schema
}

func compileSchema(schema json.RawMessage) (any, *jsonschema.Schema, error) {
	key := string(schema)
	if v, ok := schemaCache.Load(key); ok {
		c := v.(*compiledSchema)
		return c.doc, c.sch, nil
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
	if err != nil {
		return nil, nil, err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("tool.json", doc); err != nil {
		return nil, nil, err
	}
	sch, err := c.Compile("tool.json")
	if err != nil {
		return nil, nil, err
	}
	schemaCache.Store(key, &compiledSchema{doc: doc, sch: sch})
	return doc, sch, nil
}

func coerce(v any, schema any) any {
	s, ok := schema.(map[string]any)
	if !ok {
		return v
	}
	types := schemaTypes(s)

	if types["array"] {
		if _, isArr := v.([]any); !isArr && v != nil {
			v = []any{v}
		}
		if arr, isArr := v.([]any); isArr {
			for i := range arr {
				arr[i] = coerce(arr[i], s["items"])
			}
		}
		return v
	}

	if obj, isObj := v.(map[string]any); isObj {
		props, _ := s["properties"].(map[string]any)
		required := map[string]bool{}
		if req, ok := s["required"].([]any); ok {
			for _, r := range req {
				if name, ok := r.(string); ok {
					required[name] = true
				}
			}
		}
		for name, val := range obj {
			if val == nil && !required[name] {
				delete(obj, name)
				continue
			}
			if ps, ok := props[name]; ok {
				obj[name] = coerce(val, ps)
			}
		}
		return obj
	}

	switch val := v.(type) {
	case string:
		t := strings.TrimSpace(val)
		if (types["number"] || types["integer"]) && !types["string"] {
			if n, err := strconv.ParseFloat(t, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
				return json.Number(t)
			}
		}
		if types["boolean"] && !types["string"] {
			switch strings.ToLower(t) {
			case "true":
				return true
			case "false":
				return false
			}
		}
	case json.Number:
		if types["string"] && !types["number"] && !types["integer"] {
			return string(val)
		}
	}
	return v
}

func schemaTypes(s map[string]any) map[string]bool {
	out := map[string]bool{}
	switch t := s["type"].(type) {
	case string:
		out[t] = true
	case []any:
		for _, x := range t {
			if name, ok := x.(string); ok {
				out[name] = true
			}
		}
	}
	return out
}

func formatValidationError(err error) string {
	verr, ok := err.(*jsonschema.ValidationError)
	if !ok {
		return "  - " + err.Error()
	}
	var lines []string
	seen := map[string]bool{}
	for _, unit := range verr.BasicOutput().Errors {
		if unit.Error == nil {
			continue
		}
		msg := unit.Error.String()
		if strings.HasPrefix(msg, "validation failed") {
			continue
		}
		line := fmt.Sprintf("  - %s: %s", formatPointer(unit.InstanceLocation), msg)
		if !seen[line] {
			seen[line] = true
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return "  - " + strings.TrimSpace(err.Error())
	}
	return strings.Join(lines, "\n")
}

func formatPointer(p string) string {
	if p == "" {
		return "root"
	}
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, part := range parts {
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
	}
	return strings.Join(parts, ".")
}

func indentJSON(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") != nil {
		return string(raw)
	}
	return b.String()
}
