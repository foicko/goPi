package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// ValidateToolCall 按名字找到工具，再校验参数。对应 pi 的 validateToolCall（packages/ai/src/utils/validation.ts）。
// 返回的错误信息是写给模型看的，agent 应该把它原样放进一条 IsError 的工具结果里。
//
// 为什么"找不到工具""参数不对"不让 agent 循环失败，而是作为工具结果交还给模型：
// 模型看到 "Tool \"reed\" not found" 或 "path: missing" 之后通常会自己改正再调一次，
// 这比直接终止整个任务好得多。错误文字首字母大写、带上收到的参数，都是为了让模型读得懂。
func ValidateToolCall(tools []Tool, call ToolCall) (Tool, json.RawMessage, error) {
	// 工具通常只有个位数，线性查找就够了，不需要 map。
	for _, t := range tools {
		if t.Name == call.Name {
			args, err := ValidateToolArguments(t, call)
			return t, args, err
		}
	}
	return Tool{}, nil, fmt.Errorf("Tool %q not found", call.Name)
}

// ValidateToolArguments 先按 schema 做宽松转换，再用 JSON Schema 校验。成功时返回转换后的参数 JSON，
// 工具可以直接 json.Unmarshal 进自己的参数结构体。
//
// 宽松转换和 pi 一样（pi-schema 的 coerce），因为模型经常：
//   - 数字、布尔值写成字符串："42"、"true"；
//   - 数组只给一个元素："a.go" 而不是 ["a.go"]；
//   - 可选参数写 null 表示"不填"。
func ValidateToolArguments(tool Tool, call ToolCall) (json.RawMessage, error) {
	// provider 在块结束时解析参数失败（通常是输出被截断）会把原因写在 ArgumentsError 里，
	// 这时 Arguments 只是占位的 {}，校验它没有意义。
	if call.ArgumentsError != "" {
		return nil, fmt.Errorf("Invalid arguments for tool %q: %s", call.Name, call.ArgumentsError)
	}
	raw := call.Arguments
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage("{}")
	}
	// 没有声明参数 schema 的工具：什么都接受。
	if len(tool.Parameters) == 0 {
		return raw, nil
	}

	schemaDoc, sch, err := compileSchema(tool.Parameters)
	if err != nil {
		// 这是工具作者的错，不是模型的错，所以用小写开头的普通错误信息。
		return nil, fmt.Errorf("tool %q has an invalid parameter schema: %w", tool.Name, err)
	}
	// 用 jsonschema 自己的 UnmarshalJSON 而不是 encoding/json：它把数字解成 json.Number，
	// 不会把大整数变成 float64 丢精度，校验 integer 时也能区分 1 和 1.5。
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("Invalid arguments for tool %q: %v\n\nReceived arguments:\n%s", call.Name, err, raw)
	}
	// 顺序很重要：先宽松转换，再严格校验。转换修不好的，才作为错误报给模型。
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

// schemaCache 缓存编译好的 schema：agent 每次工具调用都要校验，而同一个工具的 schema 不会变，
// 编译（解析 JSON、解析 $ref、建立校验树）比校验本身贵得多。
// 用 sync.Map 是因为并行执行工具（阶段 6）时会有多个 goroutine 同时读写；
// 它适合这种"写一次、读很多次"的场景。两个 goroutine 同时编译同一个 schema 也没关系，结果一样。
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
	// 编译器按 URL 找 schema；工具的 schema 不在任何文件里，就给它起个名字 "tool.json" 注册进去。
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

// coerce 按 schema 把常见的"差不多对"的值转成正确的类型。只处理 properties / items 能直接走到的位置，
// anyOf / oneOf 之类的组合不猜，交给校验报错。
//
// 这是一个沿着 schema 和值同时往下走的递归：v 是解码后的 JSON 值（map[string]any、[]any、
// string、json.Number、bool、nil），schema 是对应位置的子 schema。
// 例：schema {"type":"integer"}，v 是 "10" → 返回 json.Number("10")。
func coerce(v any, schema any) any {
	s, ok := schema.(map[string]any)
	if !ok {
		return v
	}
	types := schemaTypes(s)

	// 数组：单个值包成数组，再逐个元素按 items 继续转换。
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

	// 对象：按 properties 逐个字段递归。在 range 循环里 delete 当前键是安全的（Go 规范允许）。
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
				delete(obj, name) // 可选参数写 null = 不填
				continue
			}
			if ps, ok := props[name]; ok {
				obj[name] = coerce(val, ps)
			}
		}
		return obj
	}

	// 标量：只在 schema 不接受原类型时才转换。
	// 例如 type: ["string", "number"] 时 "42" 本来就合法，保持字符串不动。
	switch val := v.(type) {
	case string:
		t := strings.TrimSpace(val)
		if (types["number"] || types["integer"]) && !types["string"] {
			if _, err := strconv.ParseFloat(t, 64); err == nil {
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

// schemaTypes 读出 schema 的 type，统一成集合：JSON Schema 里 type 可以是 "string"，也可以是 ["string", "null"]。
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

// formatValidationError 把校验错误整理成"  - 路径: 原因"的列表，路径写成 edits.0.oldText 的形式。
func formatValidationError(err error) string {
	verr, ok := err.(*jsonschema.ValidationError)
	if !ok {
		return "  - " + err.Error()
	}
	// BasicOutput 是 JSON Schema 规范定义的"扁平"错误输出：每个出错的位置一条。
	// 同一位置可能因为多个关键字重复出现，用 seen 去重。
	var lines []string
	seen := map[string]bool{}
	for _, unit := range verr.BasicOutput().Errors {
		if unit.Error == nil {
			continue
		}
		msg := unit.Error.String()
		if strings.HasPrefix(msg, "validation failed") {
			continue // 只是"下面有错误"的汇总行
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

// formatPointer 把 JSON Pointer（RFC 6901，例如 "/edits/0/oldText"）写成 pi 的点号路径 "edits.0.oldText"。
// JSON Pointer 里 "~1" 表示 "/"、"~0" 表示 "~"；先替换 ~1 再替换 ~0，顺序反了 "~01" 会被错误还原。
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

// indentJSON 把参数缩进打印，放进错误信息里让模型看清自己发了什么；不是合法 JSON 时原样返回。
func indentJSON(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") != nil {
		return string(raw)
	}
	return b.String()
}
