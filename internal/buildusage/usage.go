// Package buildusage estimates source build costs for parallel admission.
// Values are scheduling hints, never enforced limits on a worker.
package buildusage

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

type Cost struct {
	MemoryMiB int64 `json:"memory_mib"`
	MilliCPU  int64 `json:"millicpu"`
}

func (c *Cost) Observe(sample Cost) {
	c.MemoryMiB = max(c.MemoryMiB, sample.MemoryMiB)
	c.MilliCPU = max(c.MilliCPU, sample.MilliCPU)
}

func (c Cost) valid() bool {
	return c.MemoryMiB > 0 && c.MemoryMiB <= 1<<40 && c.MilliCPU > 0 && c.MilliCPU <= 1<<40
}

type Plan struct {
	Budget Cost `json:"budget"`
	// Aligned to install actions. A zero entry means no usable history.
	Costs []Cost `json:"costs"`
}

func (p *Plan) Validate(n int) error {
	if p == nil {
		return nil
	}
	if !p.Budget.valid() || len(p.Costs) != n {
		return fmt.Errorf("invalid build budget or action count")
	}
	for _, c := range p.Costs {
		if c != (Cost{}) && !c.valid() {
			return fmt.Errorf("invalid build resource estimate")
		}
	}
	return nil
}

func (p *Plan) Reserve(i int) Cost {
	c := p.Costs[i]
	if c == (Cost{}) {
		return Cost{MemoryMiB: 256, MilliCPU: 1000}
	}
	return c
}

func CheckLimits(smart bool, memory, cpus int64) error {
	if memory < 0 || memory > 1<<40 || cpus < 0 || cpus > 1<<30 {
		return fmt.Errorf("invalid --jobs-memory-mib or --jobs-cpus budget")
	}
	if !smart && (memory != 0 || cpus != 0) {
		return fmt.Errorf("--jobs-memory-mib and --jobs-cpus require --smart-jobs")
	}
	return nil
}

// Use stable capacity for reviewed plans. Free memory fluctuates even between
// preview and approval. A custom budget lets an admin reserve more headroom.
func Budget(memory, cpus int64) Cost {
	var info syscall.Sysinfo_t
	total := int64(1 << 40)
	if syscall.Sysinfo(&info) == nil {
		total = int64((uint64(info.Totalram) * uint64(info.Unit)) >> 20)
	}
	raw, _ := os.ReadFile("/proc/self/cgroup")
	for line := range strings.SplitSeq(string(raw), "\n") {
		if path, ok := strings.CutPrefix(line, "0::/"); ok {
			total = hierarchyLimit("/sys/fs/cgroup", path, total)
			break
		}
	}
	if memory == 0 {
		memory = max(1, total*3/4)
	}
	if cpus == 0 {
		cpus = int64(runtime.GOMAXPROCS(0))
	}
	return Cost{memory, cpus * 1000}
}

func hierarchyLimit(root, relative string, total int64) int64 {
	for dir := filepath.Clean("/" + relative); ; dir = filepath.Dir(dir) {
		data, err := os.ReadFile(filepath.Join(root, dir, "memory.max"))
		if err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil && v > 0 {
				total = min(total, max(1, v>>20))
			}
		}
		if dir == "/" {
			return total
		}
	}
}
