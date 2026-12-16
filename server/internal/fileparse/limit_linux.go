//go:build linux

package fileparse

import "syscall"

// limitThisProcess: memory, CPU time and no core file for the child. Not supported everywhere; the parent's time
// limit stays. Not RLIMIT_AS: the Go runtime reserves large address ranges at start and fails at random under an
// address space limit, so the limit is on the data segment (RLIMIT_DATA: the private memory it really maps).
func limitThisProcess() {
	limit := func(resource int, value uint64) {
		_ = syscall.Setrlimit(resource, &syscall.Rlimit{Cur: value, Max: value})
	}
	limit(syscall.RLIMIT_DATA, childMemoryBytes)
	limit(syscall.RLIMIT_CPU, childCPUSeconds)
	limit(syscall.RLIMIT_CORE, 0)
}
