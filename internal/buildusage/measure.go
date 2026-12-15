package buildusage

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Monitor a single phase worker, including nested compilers. The wait status
// accounts for short-lived children but reports only the largest individual
// RSS. Periodic subtree samples capture simultaneous use, including shared pages.
func Monitor(pid int, report func(Cost)) func(*os.ProcessState) {
	if report == nil {
		return nil
	}
	start := time.Now()
	stop, peak := make(chan struct{}), make(chan int64, 1)
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		var high int64
		for {
			select {
			case <-stop:
				peak <- high
				return
			case <-ticker.C:
				high = max(high, treeRSS(pid))
			}
		}
	}()
	return func(state *os.ProcessState) {
		elapsed := max(time.Since(start), time.Second)
		close(stop)
		kib := <-peak
		if state == nil || !state.Success() {
			return
		}
		if r, ok := state.SysUsage().(*syscall.Rusage); ok {
			kib = max(kib, int64(r.Maxrss))
		}
		cpu := state.UserTime() + state.SystemTime()
		report(Cost{(kib + 1023) / 1024, max(100, int64(1000*float64(cpu)/float64(elapsed)))})
	}
}

// Walk only this worker's descendants. Missing procfs data, disappearing
// processes and inaccessible children are normal. Bound work per sample.
func treeRSS(pid int) int64 {
	pending := []string{strconv.Itoa(pid)}
	seen := map[string]bool{}
	var pages int64
	for len(pending) > 0 && len(seen) < 4096 {
		p := pending[0]
		pending = pending[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		base := "/proc/" + p + "/"
		stat, _ := os.ReadFile(base + "statm")
		if f := strings.Fields(string(stat)); len(f) >= 2 {
			v, _ := strconv.ParseInt(f[1], 10, 64)
			pages += v
		}
		children, _ := os.ReadFile(base + "task/" + p + "/children")
		pending = append(pending, strings.Fields(string(children))...)
	}
	return pages * int64(os.Getpagesize()) / 1024
}
