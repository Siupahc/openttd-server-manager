package process

// Metrics is a sample of the resource usage of a process. Both values are zero
// on platforms without a sampler (everything but Linux).
type Metrics struct {
	// CPUPercent is the CPU time used since the previous sample, relative to
	// one core: a process keeping two cores busy reports 200.
	CPUPercent float64 `json:"cpuPercent"`
	// MemoryBytes is the resident set size.
	MemoryBytes uint64 `json:"memoryBytes"`
}
