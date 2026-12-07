//go:build linux

package fileparse

import "syscall"

// limitThisProcess: memory, CPU time and no core file for the child (limit_this_process). Not supported
// everywhere; the parent's time limit stays. Rust limits the address space (RLIMIT_AS); the Go runtime reserves
// large address ranges at start and fails at random under that limit, so Go limits the data segment
// (RLIMIT_DATA: the private memory it really maps) with the same size.
func limitThisProcess() {
	limit := func(resource int, value uint64) {
		_ = syscall.Setrlimit(resource, &syscall.Rlimit{Cur: value, Max: value})
	}
	limit(syscall.RLIMIT_DATA, childMemoryBytes)
	limit(syscall.RLIMIT_CPU, childCPUSeconds)
	limit(syscall.RLIMIT_CORE, 0)
}
