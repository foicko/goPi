package main

// 系统提示词预设的列表（goPi 增加，pi 没有）：RPC 的 list_system_prompts 用它，桌面端设置页"对话"一栏显示。
// 预设本身的加载和格式在 coding/system_prompt_files.go。

import (
	"os"

	"gopi/coding"
	"gopi/config"
)

// systemPromptPreset 是一个预设文件（system-prompts/*.md）。
type systemPromptPreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Mode        string `json:"mode"`
	Content     string `json:"content"`
	FilePath    string `json:"filePath"`
	Source      string `json:"source"`
}

// systemPrompts 是 list_system_prompts 的回应：现在选中的预设、是否被 -system-prompt 盖过、扫描的目录和全部预设。
type systemPrompts struct {
	Active     string               `json:"active"`
	Overridden bool                 `json:"overridden,omitempty"`
	Dirs       []string             `json:"dirs"`
	Presets    []systemPromptPreset `json:"presets"`
}

// listSystemPrompts 每次现扫一遍预设目录（改了文件不用重启）。cwd 为空时用当前目录。
func listSystemPrompts(c options, store *config.Store) systemPrompts {
	cwd := c.cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	presets, _ := coding.LoadSystemPromptPresets(cwd, agentDir())
	out := make([]systemPromptPreset, 0, len(presets))
	for _, p := range presets {
		out = append(out, systemPromptPreset{ID: p.ID, Name: p.Name, Description: p.Description, Mode: p.Mode, Content: p.Content, FilePath: p.FilePath, Source: p.Source})
	}
	active := store.SystemPrompt()
	if active == "" {
		if _, ok := coding.FindSystemPromptPreset(presets, "default"); ok {
			active = "default"
		}
	}
	return systemPrompts{Active: active, Overridden: c.systemPrompt != "", Dirs: coding.SystemPromptPresetDirs(cwd, agentDir()), Presets: out}
}
