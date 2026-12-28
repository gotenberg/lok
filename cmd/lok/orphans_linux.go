package main

import (
	"fmt"
	"os"
	"syscall"
)

// prSetChildSubreaper is PR_SET_CHILD_SUBREAPER of prctl(2), which the syscall
// package does not name.
const prSetChildSubreaper = 36

// adoptOrphans makes the kernel hand this process the descendants whose parent
// ends, rather than to the first process of the system or container: one that
// also left the process group stays below this process, where the caller finds
// it. Such a process, once ended, stays a zombie until this one exits:
// reaping it here could take the exit status LibreOffice waits for.
func adoptOrphans() {
	_, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0)
	if errno != 0 {
		// Best effort: conversions do not depend on it.
		fmt.Fprintf(os.Stderr, "warning: could not adopt orphaned processes: %v\n", errno)
	}
}
