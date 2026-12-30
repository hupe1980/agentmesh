package wasm

import (
	"fmt"
	"time"
)

// SandboxPolicy sets per-call limits. The guest has no network or filesystem
// mounts. Host writers must be safe for concurrent calls.
type SandboxPolicy struct {
	Timeout       time.Duration
	MaxMemory     int64 // bytes of linear memory, rounded down to whole 64 KiB pages
	MaxOutputSize int64 // bytes per result or redirected stream
}

// DefaultSandboxPolicy allows five seconds and 100 MiB of linear memory.
func DefaultSandboxPolicy() *SandboxPolicy {
	return &SandboxPolicy{Timeout: 5 * time.Second, MaxMemory: 100 << 20, MaxOutputSize: 1 << 20}
}

// ComputeOnlyPolicy increases the execution budget for local computation.
func ComputeOnlyPolicy() *SandboxPolicy {
	return &SandboxPolicy{Timeout: 10 * time.Second, MaxMemory: 200 << 20, MaxOutputSize: 1 << 20}
}

func (p *SandboxPolicy) memoryPages() (uint32, error) {
	if p == nil || p.Timeout <= 0 || p.MaxOutputSize <= 0 {
		return 0, fmt.Errorf("WASM requires positive time and output limits")
	}
	if p.MaxMemory < 1<<16 || p.MaxMemory > 1<<32 {
		return 0, fmt.Errorf("WASM memory must be between 64 KiB and 4 GiB")
	}
	return uint32(p.MaxMemory >> 16), nil
}
