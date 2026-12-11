package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"nettools/internal/db"
	"nettools/internal/db/models"
	"nettools/internal/enginelock"
	"nettools/internal/logger"
)

// Engine modes.
const (
	modeDesktop  = "desktop"  // desktop application owning the engine
	modeHeadless = "headless" // --headless (console)
	modeService  = "service"  // Windows service
)

// acquireEngine takes the engine lock of a data directory. Only one engine
// (desktop, headless or service) may run per data directory, so that the
// scheduler and tasks never execute twice.
func (a *App) acquireEngine(dataDir string) error {
	if a.mode == "" {
		a.mode = modeDesktop
	}
	a.startedAt = time.Now().UTC()
	lock, err := enginelock.Acquire(dataDir, enginelock.Info{PID: os.Getpid(), Mode: a.mode, Version: appVersion(), StartedAt: a.startedAt})
	if err != nil {
		return err
	}
	a.engineLock = lock
	return nil
}

// engineInfo feeds system.engine and the metrics endpoint.
func (a *App) engineInfo() map[string]any {
	info := map[string]any{
		"mode": a.mode, "pid": os.Getpid(), "version": appVersion(), "started_at": a.startedAt,
		"uptime_seconds": int64(time.Since(a.startedAt).Seconds()), "ssh_host_key_policy": a.currentHostKeyPolicy(),
	}
	dbOK := false
	if db.Ready() {
		if sqlDB, err := db.DB.DB(); err == nil && sqlDB.Ping() == nil {
			dbOK = true
		}
		var enabled int64
		db.DB.Model(&models.ScheduledJob{}).Where("enabled = ?", true).Count(&enabled)
		info["scheduled_jobs"] = int(enabled)
		var mismatches int64
		db.DB.Model(&models.SSHHostKey{}).Where("status <> ?", "trusted").Count(&mismatches)
		info["ssh_host_keys_to_review"] = int(mismatches)
	}
	info["database"] = map[bool]string{true: "ok", false: "unavailable"}[dbOK]
	info["scheduler"] = map[bool]string{true: "running", false: "stopped"}[a.sched != nil]
	a.mu.Lock()
	tasks := make([]string, 0, len(a.taskCancels))
	for k := range a.taskCancels {
		tasks = append(tasks, k)
	}
	a.mu.Unlock()
	info["running_tasks"] = tasks
	return info
}

// publishAPIURL records the engine API address in the lock file, so that a
// desktop interface started later connects to this engine.
func (a *App) publishAPIURL() {
	if a.engineLock == nil || a.apiRt == nil {
		return
	}
	st := a.apiRt.srv.Status()
	if st.Running {
		a.engineLock.SetAPIURL(st.BaseURL)
	} else {
		a.engineLock.SetAPIURL("")
	}
}

// stopEngine stops the engine gracefully: no new API job, running jobs and
// tasks cancelled and awaited (bounded), scheduler stopped, database closed,
// lock released. Jobs that did not stop are marked interrupted at next start.
func (a *App) stopEngine(timeout time.Duration) {
	if a.remote != nil {
		a.remote.close()
		return
	}
	if a.engineLock == nil && a.apiRt == nil && a.sched == nil {
		return
	}
	deadline := time.Now().Add(timeout)
	if a.apiRt != nil {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		if left := a.apiRt.srv.Shutdown(ctx); left > 0 {
			logger.Info(fmt.Sprintf("arrêt : %d tâche(s) API toujours en cours, marquées interrompues au prochain démarrage", left))
		}
		cancel()
	}
	a.StopAllTasks()
	if a.sched != nil {
		done := make(chan struct{})
		go func() { a.sched.Stop(); close(done) }()
		select {
		case <-done:
		case <-time.After(time.Until(deadline)):
			logger.Info("arrêt : une tâche planifiée ne s'est pas terminée à temps")
		}
		a.sched = nil
	}
	if a.cancelRun != nil {
		a.cancelRun()
	}
	logger.Info("NetTools arrêté proprement")
	logger.Close()
	db.Close()
	a.engineLock.Release()
	a.engineLock = nil
}
