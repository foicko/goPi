package main

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func message(text string, flags uint32) int32 {
	t, _ := windows.UTF16PtrFromString(text)
	title, _ := windows.UTF16PtrFromString("goPi · 检查更新")
	n, _ := windows.MessageBox(0, t, title, flags|windows.MB_SETFOREGROUND)
	return n
}
func updateNotice(mode, text string) {
	if mode == "-update-ui" {
		message(text, windows.MB_OK)
		return
	}
	fmt.Println(text)
}
func confirmUpdate(text string) bool { return message(text, windows.MB_YESNO) == 6 }

func applyInstaller(path, signer string) error {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	check := exec.Command(filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command",
		`$s=Get-AuthenticodeSignature -LiteralPath $env:GOPI_UPDATE_FILE; if ($s.Status -ne 'Valid' -or $s.SignerCertificate.Thumbprint -ne $env:GOPI_UPDATE_SIGNER) {exit 1}`)
	check.Env = append(os.Environ(), "GOPI_UPDATE_FILE="+path, "GOPI_UPDATE_SIGNER="+signer)
	check.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := check.Run(); err != nil {
		return fmt.Errorf("无法确认更新包的发布者签名: %w", err)
	}
	// Do not wait for Setup from the running backend: it needs to replace this executable.
	cmd := exec.Command(path, "/SILENT", "/NORESTART", "/SP-")
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
