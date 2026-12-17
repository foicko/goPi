package shell

import (
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestJobOwnerLost(t *testing.T) {
	if os.Getenv("GOPI_TEST_JOB_CHILD") == "1" {
		os.Stdout.Write([]byte("ready"))
		time.Sleep(15 * time.Second)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestJobOwnerLost$")
	cmd.Env = append(os.Environ(), "GOPI_TEST_JOB_CHILD=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var ready [5]byte
	if _, err := io.ReadFull(stdout, ready[:]); err != nil || string(ready[:]) != "ready" {
		t.Fatal(err, string(ready[:]))
	}
	tree := attachTree(cmd.Process)
	if tree.job == 0 {
		t.Fatal("failed to assign test process to job")
	}
	// Close without disarming, as if the owner process had exited unexpectedly.
	if err := windows.CloseHandle(tree.job); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	// Windows can report exit code zero when the last job handle closes.
	case <-time.After(5 * time.Second):
		t.Fatal("child still running")
	}
}
