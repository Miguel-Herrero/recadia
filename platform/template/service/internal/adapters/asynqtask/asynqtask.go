// Package asynqtask implements ports.TaskQueue and runs the task worker on asynq.
//
// A task is work for one consumer, with retries and scheduling. A fact that
// many consumers react to is an event: see package natsbus.
package asynqtask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/semconv/v1.45.0/messagingconv"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

// TypeIndexItem is the task type for indexing an item.
const TypeIndexItem = "item:index"

type indexItemPayload struct {
	ItemID domain.ItemID `json:"item_id"`
}

// Queue enqueues tasks.
type Queue struct {
	client *asynq.Client
	queue  string
}

// NewQueue returns a Queue on the given Redis.
func NewQueue(redis asynq.RedisConnOpt, queue string) *Queue {
	return &Queue{client: asynq.NewClient(redis), queue: queue}
}

// Close releases the Redis connection.
func (q *Queue) Close() error { return q.client.Close() }

// EnqueueIndexItem schedules indexing. The dedupe key becomes the task ID, so
// enqueuing the same key again while the task is kept is a no-op.
func (q *Queue) EnqueueIndexItem(ctx context.Context, id domain.ItemID, dedupeKey string) error {
	payload, err := json.Marshal(indexItemPayload{ItemID: id})
	if err != nil {
		return fmt.Errorf("encode task: %w", err)
	}
	task := asynq.NewTask(TypeIndexItem, payload,
		asynq.TaskID(dedupeKey),
		asynq.Queue(q.queue),
		asynq.MaxRetry(10),
		asynq.Timeout(30*time.Second),
		asynq.Retention(24*time.Hour),
	)
	_, err = q.client.EnqueueContext(ctx, task)
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("enqueue %s: %w", TypeIndexItem, err)
	}
	return nil
}

// Indexer is the use case the worker calls.
type Indexer interface {
	IndexItem(ctx context.Context, id domain.ItemID) error
}

// NewWorker returns an asynq server and the handler that runs the tasks.
// Start it with srv.Start(mux) and stop it with srv.Shutdown().
func NewWorker(redis asynq.RedisConnOpt, queue string, concurrency int, uc Indexer, log *slog.Logger) (*asynq.Server, *asynq.ServeMux, error) {
	duration, err := messagingconv.NewProcessDuration(otel.Meter("asynqtask"))
	if err != nil {
		return nil, nil, fmt.Errorf("process duration metric: %w", err)
	}
	srv := asynq.NewServer(redis, asynq.Config{
		Concurrency:     concurrency,
		Queues:          map[string]int{queue: 1},
		ShutdownTimeout: 20 * time.Second,
		Logger:          slogAdapter{log},
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, t *asynq.Task, err error) {
			log.ErrorContext(ctx, "task failed", "type", t.Type(), "error", err)
		}),
	})
	mux := asynq.NewServeMux()
	mux.Use(measure(duration, queue))
	mux.HandleFunc(TypeIndexItem, func(ctx context.Context, t *asynq.Task) error {
		var p indexItemPayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil || p.ItemID == "" {
			// Retrying a malformed task cannot succeed: archive it at once.
			return fmt.Errorf("malformed %s task: %w", TypeIndexItem, asynq.SkipRetry)
		}
		err := uc.IndexItem(ctx, p.ItemID)
		if errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
		}
		return err
	})
	return srv, mux, nil
}

// measure records how long each task took and, when it failed, whether asynq
// will retry it.
func measure(duration messagingconv.ProcessDuration, queue string) asynq.MiddlewareFunc {
	return func(next asynq.Handler) asynq.Handler {
		return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
			start := time.Now()
			err := next.ProcessTask(ctx, t)
			attrs := []attribute.KeyValue{duration.AttrDestinationName(t.Type()), duration.AttrConsumerGroupName(queue)}
			switch {
			case err == nil:
			case errors.Is(err, asynq.SkipRetry):
				attrs = append(attrs, duration.AttrErrorType("skip_retry"))
			default:
				attrs = append(attrs, duration.AttrErrorType("retry"))
			}
			duration.Record(ctx, time.Since(start).Seconds(), "process", messagingconv.SystemNameAttr("asynq"), attrs...)
			return err
		})
	}
}

type slogAdapter struct{ l *slog.Logger }

func (a slogAdapter) Debug(args ...any) { a.l.Debug(fmt.Sprint(args...)) }
func (a slogAdapter) Info(args ...any)  { a.l.Info(fmt.Sprint(args...)) }
func (a slogAdapter) Warn(args ...any)  { a.l.Warn(fmt.Sprint(args...)) }
func (a slogAdapter) Error(args ...any) { a.l.Error(fmt.Sprint(args...)) }
func (a slogAdapter) Fatal(args ...any) { a.l.Error(fmt.Sprint(args...)) }
