//go:build linux

package fileparse

import "syscall"

// limitThisProcess: memory, CPU time and no core file for the child (limit_this_process). Not supported
// everywhere; the parent's time limit stays.
func limitThisProcess() {
	limit := func(resource int, value uint64) {
		_ = syscall.Setrlimit(resource, &syscall.Rlimit{Cur: value, Max: value})
	}
	limit(syscall.RLIMIT_AS, childMemoryBytes)
	limit(syscall.RLIMIT_CPU, childCPUSeconds)
	limit(syscall.RLIMIT_CORE, 0)
}
