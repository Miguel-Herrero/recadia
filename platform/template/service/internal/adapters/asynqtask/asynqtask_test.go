package asynqtask_test

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/asynqtask"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

type recorder struct {
	mu  sync.Mutex
	got []domain.ItemID
}

func (r *recorder) IndexItem(_ context.Context, id domain.ItemID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, id)
	return nil
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.got)
}

func TestEnqueueDeduplicatesAndWorkerRunsTheTask(t *testing.T) {
	redis := asynq.RedisClientOpt{Addr: testinfra.Redis(t)}
	ctx := context.Background()
	q := asynqtask.NewQueue(redis, "test")
	t.Cleanup(func() { _ = q.Close() })

	for range 3 {
		if err := q.EnqueueIndexItem(ctx, "item-1", "event-1"); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.EnqueueIndexItem(ctx, "item-2", "event-2"); err != nil {
		t.Fatal(err)
	}

	rec := &recorder{}
	srv, mux, err := asynqtask.NewWorker(redis, "test", 2, rec, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)

	deadline := time.Now().Add(15 * time.Second)
	for rec.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond) // a duplicate would arrive in this window
	if got := rec.count(); got != 2 {
		t.Fatalf("ran %d tasks, want 2 (three enqueues of event-1 are one task)", got)
	}
}
