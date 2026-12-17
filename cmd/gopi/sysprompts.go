package main

import (
	"os"

	"gopi/coding"
	"gopi/config"
)

type systemPromptPreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Mode        string `json:"mode"`
	Content     string `json:"content"`
	FilePath    string `json:"filePath"`
	Source      string `json:"source"`
}

type systemPrompts struct {
	Active     string               `json:"active"`
	Overridden bool                 `json:"overridden,omitempty"`
	Dirs       []string             `json:"dirs"`
	Presets    []systemPromptPreset `json:"presets"`
}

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
