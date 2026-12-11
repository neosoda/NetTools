package scheduler

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nettools/internal/db"
	"nettools/internal/db/models"
	"nettools/internal/logger"
)

func TestValidateCronExpression(t *testing.T) {
	if err := validateCronExpression("0 15 2 * * *"); err != nil {
		t.Fatalf("expected valid cron expression, got error: %v", err)
	}
}

func TestValidateCronExpressionRejectsInvalid(t *testing.T) {
	if err := validateCronExpression("invalid cron"); err == nil {
		t.Fatal("expected invalid cron expression to be rejected")
	}
}

// Two engines sharing a database (or a job firing twice) must not execute the
// same occurrence twice.
func TestOccurrenceExecutedOnce(t *testing.T) {
	if err := db.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := logger.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(logger.Close) // Windows cannot remove an open log file
	job := &models.ScheduledJob{ID: "j1", Name: "backup", JobType: "backup", CronExpression: "0 0 3 * * *", Enabled: true}
	if err := db.DB.Create(job).Error; err != nil {
		t.Fatal(err)
	}
	var runs atomic.Int32
	runner := func(ctx context.Context, _ string, _ map[string]interface{}) error {
		runs.Add(1)
		time.Sleep(100 * time.Millisecond)
		return nil
	}
	engines := []*Scheduler{Init(runner), Init(runner)}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(s *Scheduler) {
			defer wg.Done()
			j := *job
			s.executeJob(context.Background(), &j)
		}(engines[i%2])
	}
	wg.Wait()
	if n := runs.Load(); n != 1 {
		t.Fatalf("occurrence executed %d times, want 1", n)
	}
}
