//go:build !windows

package main

import "fmt"

func updateNotice(_, text string) { fmt.Println(text) }
func confirmUpdate(string) bool   { return false }
func applyInstaller(string, string) error {
	return fmt.Errorf("仅 Windows 安装版支持自动升级")
}
