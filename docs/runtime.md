# Size a Go service for production

Start with the Go toolchain pinned in [mise.toml](../mise.toml) and the [image build](../build/Dockerfile). The image leaves runtime policy to Go and the deployment. Set process variables before startup. Check the actual binary with `go version -m` outside the image and the limits applied to the running process. Record the image digest, environment overrides, resource limits and a known-good rollback configuration together.

## Choose a CPU budget

Leave `GOMAXPROCS` unset. With the template's [go.mod](../go.mod) and Go 1.27 on Linux, [Go considers affinity and the leaf cgroup CPU quota](https://pkg.go.dev/runtime@go1.27.5#GOMAXPROCS). Divide quota by period, round up and use at least two execution slots, capped by available CPUs. Without a readable quota, expect the available CPU count. Check parent limits separately. A [tighter ancestor or cgroup migration](https://github.com/golang/go/blob/go1.27.5/src/runtime/cgroup_linux.go#L11-L26) can escape detection.

A Kubernetes CPU request influences placement and sharing. It supplies no runtime ceiling. Check contention on the intended nodes before choosing a fixed value. Go periodically updates its default when affinity or quota changes. A positive override, including a positive call to `runtime.GOMAXPROCS`, disables updates. Read the current value with `runtime.GOMAXPROCS(0)`. On older modules check the [compatibility defaults](https://go.dev/doc/godebug) for `containermaxprocs` and `updatemaxprocs`.

At 500m with a 100 ms period, two busy threads could spend 50 CPU-ms in 25 ms. If throttling coincides with missed deadlines, compare the default with one slot under equal offered load. One slot can still exhaust the quota. Compare more CPU separately. Remove an unsuccessful override and restart.

## Set a memory budget

Go 1.27 starts with an effectively unlimited `GOMEMLIMIT`. Keep `GOGC` unset (100). For a service with a known allocation, compute a candidate in the deployment and pass it as `GOMEMLIMIT`.

1. Find the process share under the tightest applicable limit. Reserve space for siblings sharing an ancestor. Account for the host and other tenants on a VM.
2. Subtract peak charges outside Go such as native allocations, application mappings, file cache and socket buffers. Check the same scope and time window during startup, peaks, downstream stalls and shutdown.
3. Subtract a safety reserve for overshoot and measurement uncertainty. The [Go budget](https://pkg.go.dev/runtime/debug@go1.27.5#SetMemoryLimit) already includes Go stacks and runtime metadata. Keep enough space inside it for live data, those costs and allocation growth.
4. If the working set cannot fit, bound retained work or add capacity. The limit is soft. Excessive collection can slow requests and the runtime may exceed the target to preserve progress.

These examples assume one process, modern defaults and at least four CPUs available through affinity. Replace the illustrative charges and reserves with workload measurements.

| CPU quota | Expected `GOMAXPROCS` | Process share | Outside Go | Reserve | Trial `GOMEMLIMIT` |
|---|---:|---:|---:|---:|---|
| 500m | 2 | 256 MiB | 32 MiB | 32 MiB | `192MiB` |
| 1 | 2 | 512 MiB | 48 MiB | 48 MiB | `416MiB` |
| 1500m | 2 | 1024 MiB | 112 MiB | 112 MiB | `800MiB` |
| 2500m | 3 | 2048 MiB | 128 MiB | 192 MiB | `1728MiB` |
| 4 | 4 | 4096 MiB | 256 MiB | 384 MiB | `3456MiB` |

For the first row, add `--cpus=0.5 --memory=256m --memory-swap=256m -e GOMEMLIMIT=192MiB` to a [Docker run](https://docs.docker.com/engine/containers/resource_constraints/) with swap disabled. In Kubernetes set the container's CPU and memory limits to `500m` and `256Mi` and the environment value to `192MiB`. Go accepts integer bytes or binary suffixes such as `MiB`. A value like `192Mi` can fail before `main`.

Prefer rolling replacement with matched limits and environment. [In-place resize](https://kubernetes.io/docs/tasks/configure-pod-container/resize-container-resources/) leaves a running process's environment unchanged. For coordinated live changes, raise the hard limit before increasing the Go budget. Reduce demand and the Go budget, then verify actual usage and reserve fit before shrinking the hard limit. Apply the same ordering on rollback.

## Bound work separately

`MAX_IN_FLIGHT` defaults to unlimited. Size it from the per-request memory retained during a slowdown, the latency budget and dependency capacity. For example, 200 requests/s with 40 ms mean occupancy imply eight concurrent requests on average. Test around that demand with bursts. Count rejected requests and timeouts. Handler admission leaves sockets, transport buffering and any background work to their own limits.

If a service has a database pool, divide the available connections across all pools and peak replicas including rollout overlap. With 120 slots for this service and 12 simultaneous replicas, one pool per replica can use at most 10. Measure acquisition wait, cancellations and readiness under load. A connection cap still allows requests to queue.

`READINESS_DRAIN_DELAY` defaults to zero and consumes part of `SHUTDOWN_TIMEOUT`. Measure route withdrawal before adding delay. Allow time for any platform pre-stop hook plus the application shutdown budget and a margin. Test SIGTERM while work is in flight.

## Verify and roll back

Use platform telemetry alongside [runtime/metrics](https://pkg.go.dev/runtime/metrics). The generated HTTP starter includes no metrics exporter. Keep profiles and crash data private. Leave `GOTRACEBACK` at its default and keep sensitive data out of panic values and profiling labels. Go 1.27 can include those labels in tracebacks. Keep temporary `GODEBUG` diagnostics on a time-limited canary.

| Symptom | Check before tuning |
|---|---|
| Tail latency rises | Compare runnable delay (`/sched/latencies:seconds`), CPU usage, throttled periods in `cpu.stat`, pool waits and downstream spans. |
| Allocation rate rises with stable post-GC live heap | Compare allocation profiles at equal work. Remove avoidable allocations before trading more memory for lower GC CPU. |
| Live heap grows across comparable cycles after drain | Compare retained profiles, queues, caches and goroutine stacks. Investigate retention before lowering the memory limit. |
| Container memory grows faster than Go memory | Compare `/memory/classes/total:bytes` minus `/memory/classes/heap/released:bytes` with [cgroup v2](https://docs.kernel.org/admin-guide/cgroup-v2.html) `memory.current`, `memory.stat` and `memory.events`. Inspect mappings and other processes. |
| GC CPU limiter activates | Check for an increase in `/gc/limiter/last-enabled:gc-cycle` within the same process, marking assists, pressure and deadline misses. A past activation alone cannot predict an OOM. |

Keep replicas, CPU class, payloads, dependencies and arrival schedule fixed. Change one setting at a time. Repeat steady traffic, spikes, sustained overload, memory pressure and recovery. Verify actual parallelism and budget after a resource change. Compare p95/p99, correct completions within deadline, CPU per completion, peak memory, rejections and time to drain.

Canary only if the target improvement exceeds run-to-run variation and reliability stays within the agreed limits. On a correctness failure, restart loop, unsafe memory pressure or sustained SLO regression, restore the previous image and matching resource configuration. Verify recovery with the same signals.
