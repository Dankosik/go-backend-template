package observe

import (
	"context"
	"errors"
	"math"
	"runtime/metrics"
	"slices"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/semconv/v1.45.0/goconv"
)

func registerRuntimeMetrics(m metric.Meter) error {
	processors, processorErr := goconv.NewProcessorLimit(m)
	gogc, gogcErr := goconv.NewConfigGogc(m)
	limit, limitErr := goconv.NewMemoryLimit(m)
	used, usedErr := goconv.NewMemoryUsed(m)
	goal, goalErr := goconv.NewMemoryGCGoal(m)
	allocated, allocatedErr := goconv.NewMemoryAllocated(m)
	cycles, cyclesErr := goconv.NewMemoryGCCyclesObservable(m)
	goroutines, goroutinesErr := goconv.NewGoroutineCount(m)
	live, liveErr := m.Int64ObservableUpDownCounter("shop.go.memory.gc.live", metric.WithUnit("By"))
	runnable, runnableErr := m.Int64ObservableUpDownCounter("shop.go.goroutine.runnable", metric.WithUnit("{goroutine}"))
	threads, threadsErr := m.Int64ObservableUpDownCounter("shop.go.thread.count", metric.WithUnit("{thread}"))
	limiter, limiterErr := m.Int64ObservableGauge("shop.go.gc.limiter.last_enabled_cycle", metric.WithUnit("{gc_cycle}"))
	gcCPU, cpuErr := m.Float64ObservableCounter("shop.go.gc.cpu.time", metric.WithUnit("s"))
	idle, idleErr := m.Float64ObservableCounter("shop.go.gc.mark.idle.time", metric.WithUnit("s"))
	assist, assistErr := m.Float64ObservableCounter("shop.go.gc.mark.assist.time", metric.WithUnit("s"))
	wait, waitErr := m.Float64ObservableCounter("shop.go.mutex.wait.time", metric.WithUnit("s"))
	if err := errors.Join(processorErr, gogcErr, limitErr, usedErr, goalErr, allocatedErr, cyclesErr, goroutinesErr,
		liveErr, runnableErr, threadsErr, limiterErr, cpuErr, idleErr, assistErr, waitErr); err != nil {
		return err
	}

	var batch []metrics.Sample
	sample := func(name string) int {
		batch = append(batch, metrics.Sample{Name: name})
		return len(batch) - 1
	}
	maxProcs := sample("/sched/gomaxprocs:threads")
	gcPercent := sample("/gc/gogc:percent")
	memoryLimit := sample("/gc/gomemlimit:bytes")
	total := sample("/memory/classes/total:bytes")
	released := sample("/memory/classes/heap/released:bytes")
	heapGoal := sample("/gc/heap/goal:bytes")
	heapLive := sample("/gc/heap/live:bytes")
	heapAllocs := sample("/gc/heap/allocs:bytes")
	completed := sample("/gc/cycles/total:gc-cycles")
	lastEnabled := sample("/gc/limiter/last-enabled:gc-cycle")
	goroutineCount := sample("/sched/goroutines:goroutines")
	runnableCount := sample("/sched/goroutines/runnable:goroutines")
	threadCount := sample("/sched/threads/total:threads")
	gcTime := sample("/cpu/classes/gc/total:cpu-seconds")
	idleTime := sample("/cpu/classes/gc/mark/idle:cpu-seconds")
	assistTime := sample("/cpu/classes/gc/mark/assist:cpu-seconds")
	waitTime := sample("/sync/mutex/wait/total:seconds")

	_, err := m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		samples := slices.Clone(batch)
		metrics.Read(samples)
		observeInt := func(inst metric.Int64Observable, index int) {
			v := samples[index].Value
			if v.Kind() == metrics.KindUint64 && v.Uint64() <= math.MaxInt64 {
				o.ObserveInt64(inst, int64(v.Uint64()))
			}
		}
		observeSeconds := func(inst metric.Float64Observable, index int) {
			v := samples[index].Value
			if v.Kind() == metrics.KindFloat64 && v.Float64() >= 0 && v.Float64() <= math.MaxFloat64 {
				o.ObserveFloat64(inst, v.Float64())
			}
		}
		observeInt(processors.Inst(), maxProcs)
		observeInt(gogc.Inst(), gcPercent)
		if v := samples[memoryLimit].Value; v.Kind() == metrics.KindUint64 && v.Uint64() < math.MaxInt64 {
			o.ObserveInt64(limit.Inst(), int64(v.Uint64()))
		}
		mapped, free := samples[total].Value, samples[released].Value
		if mapped.Kind() == metrics.KindUint64 && free.Kind() == metrics.KindUint64 {
			if bytes, ok := runtimeMemoryUsed(mapped.Uint64(), free.Uint64()); ok {
				o.ObserveInt64(used.Inst(), bytes)
			}
		}
		observeInt(goal.Inst(), heapGoal)
		observeInt(live, heapLive)
		observeInt(allocated.Inst(), heapAllocs)
		observeInt(cycles.Inst(), completed)
		observeInt(limiter, lastEnabled)
		observeInt(goroutines.Inst(), goroutineCount)
		observeInt(runnable, runnableCount)
		observeInt(threads, threadCount)
		observeSeconds(gcCPU, gcTime)
		observeSeconds(idle, idleTime)
		observeSeconds(assist, assistTime)
		observeSeconds(wait, waitTime)
		return nil
	}, processors.Inst(), gogc.Inst(), limit.Inst(), used.Inst(), goal.Inst(), allocated.Inst(), cycles.Inst(),
		goroutines.Inst(), live, runnable, threads, limiter, gcCPU, idle, assist, wait)
	return err
}

func runtimeMemoryUsed(total, released uint64) (int64, bool) {
	if released > total {
		return 0, false
	}
	used := total - released
	if used > math.MaxInt64 {
		return 0, false
	}
	return int64(used), true
}
