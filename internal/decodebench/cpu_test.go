package decodebench

import (
	"syscall"
	"testing"
)

// cpuLoop runs f in a b.Loop and reports process CPU time per op
// (user+system from getrusage) as cpu-ns/op. On a shared, overloaded machine
// wall time mostly measures waiting for a core; CPU time measures the work.
// Run with -cpu=1 so GC workers do not run in parallel with the benchmark.
func cpuLoop(b *testing.B, f func()) {
	b.ReportAllocs()
	var r0, r1 syscall.Rusage
	n := 0
	syscall.Getrusage(syscall.RUSAGE_SELF, &r0)
	for b.Loop() {
		f()
		n++
	}
	syscall.Getrusage(syscall.RUSAGE_SELF, &r1)
	cpu := tvNs(r1.Utime) - tvNs(r0.Utime) + tvNs(r1.Stime) - tvNs(r0.Stime)
	b.ReportMetric(float64(cpu)/float64(n), "cpu-ns/op")
}

func tvNs(t syscall.Timeval) int64 { return t.Sec*1e9 + int64(t.Usec)*1e3 }
