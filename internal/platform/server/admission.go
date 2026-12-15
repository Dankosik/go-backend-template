package server

import (
	"sync"
	"time"
)

type Admission struct {
	mu             sync.Mutex
	limit          int
	active         int
	rejected       int64
	started        time.Time
	saturatedSince time.Time
	saturated      time.Duration
}

type AdmissionSnapshot struct {
	Active    int
	Limit     int
	Rejected  int64
	Saturated time.Duration
	Elapsed   time.Duration
}

func NewAdmission(limit int) *Admission {
	if limit < 0 {
		panic("negative admission limit")
	}
	return &Admission{limit: limit, started: time.Now()}
}

func (a *Admission) TryAcquire() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.limit > 0 && a.active == a.limit {
		a.rejected++
		return false
	}
	a.active++
	if a.active == a.limit {
		a.saturatedSince = time.Now()
	}
	return true
}

func (a *Admission) Release() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active == 0 {
		panic("release without admission")
	}
	if a.active == a.limit {
		a.saturated += time.Since(a.saturatedSince)
		a.saturatedSince = time.Time{}
	}
	a.active--
}

func (a *Admission) Snapshot() AdmissionSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	saturated := a.saturated
	if !a.saturatedSince.IsZero() {
		saturated += now.Sub(a.saturatedSince)
	}
	return AdmissionSnapshot{
		Active: a.active, Limit: a.limit, Rejected: a.rejected,
		Saturated: saturated, Elapsed: now.Sub(a.started),
	}
}
