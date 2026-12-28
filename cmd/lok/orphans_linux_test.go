package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestAdoptOrphans checks that a process whose parent ended, in a session of
// its own, becomes a child of this one.
func TestAdoptOrphans(t *testing.T) {
	adoptOrphans()

	out, err := exec.Command("sh", "-c", "setsid sleep 60 >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		t.Fatalf("start the orphan: %v", err)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("read the PID of the orphan: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		_, _ = syscall.Wait4(pid, nil, 0, nil)
	})

	want := "PPid:\t" + strconv.Itoa(os.Getpid()) + "\n"
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
		if err != nil {
			t.Fatalf("read the status of the orphan: %v", err)
		}
		if strings.Contains(string(status), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the orphan is not a child of this process:\n%s", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
