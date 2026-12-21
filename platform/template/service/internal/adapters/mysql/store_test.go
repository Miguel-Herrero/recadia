package mysql_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/mysql"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

func newStore(t *testing.T) *mysql.Store {
	t.Helper()
	db, err := mysql.Open(context.Background(), testinfra.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return mysql.NewStore(db)
}

func newItem(t *testing.T, id, eventID string) (domain.Item, domain.Event) {
	t.Helper()
	item, err := domain.NewItem(domain.ItemID(id), "Bread "+id, "bakery", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e, err := domain.NewItemCreated(eventID, item)
	if err != nil {
		t.Fatal(err)
	}
	return item, e
}

// Events of one aggregate are published in the order they were saved, even when
// the second one carries an earlier time (a replica whose clock runs slow) and a
// smaller id.
func TestOutboxPublishesInWriteOrder(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	item, first := newItem(t, "00000000-0000-0000-0000-0000000000b1", "f0000000-0000-0000-0000-0000000000b1")
	if err := store.Create(ctx, item, first); err != nil {
		t.Fatal(err)
	}
	// A second event for the same item, saved later by a replica with a slow clock.
	item2, second := newItem(t, "00000000-0000-0000-0000-0000000000b2", "00000000-0000-0000-0000-0000000000b2")
	second.AggregateID = first.AggregateID
	second.OccurredAt = first.OccurredAt.Add(-time.Hour)
	if err := store.Create(ctx, item2, second); err != nil {
		t.Fatal(err)
	}
	var got []string
	if _, err := store.PublishPending(ctx, 10, func(_ context.Context, e domain.Event) error {
		got = append(got, e.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != first.ID || got[1] != second.ID {
		t.Fatalf("published %v, want [%s %s] (write order)", got, first.ID, second.ID)
	}
}

func TestOldestPendingAge(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()

	if age, err := store.OldestPendingAge(ctx); err != nil || age != 0 {
		t.Fatalf("empty outbox: age %v, err %v; want 0", age, err)
	}

	// An item created three minutes ago, whose event nobody has published.
	item, err := domain.NewItem("00000000-0000-0000-0000-0000000000a1", "Bread", "bakery", time.Now().Add(-3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	e, err := domain.NewItemCreated("10000000-0000-0000-0000-0000000000a1", item)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, item, e); err != nil {
		t.Fatal(err)
	}
	if age, err := store.OldestPendingAge(ctx); err != nil || age < 3*time.Minute || age > 4*time.Minute {
		t.Fatalf("one event waiting: age %v, err %v; want about 3m", age, err)
	}

	// Once it is published the age goes back to 0.
	if n, err := store.PublishPending(ctx, 10, func(context.Context, domain.Event) error { return nil }); err != nil || n != 1 {
		t.Fatalf("published %d, err %v", n, err)
	}
	if age, err := store.OldestPendingAge(ctx); err != nil || age != 0 {
		t.Fatalf("after publishing: age %v, err %v; want 0", age, err)
	}
}

func TestStore(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()

	t.Run("create and get", func(t *testing.T) {
		item, e := newItem(t, "00000000-0000-0000-0000-000000000001", "10000000-0000-0000-0000-000000000001")
		if err := store.Create(ctx, item, e); err != nil {
			t.Fatal(err)
		}
		got, err := store.Get(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != item.Name || !got.CreatedAt.Equal(item.CreatedAt) {
			t.Errorf("got %+v, want %+v", got, item)
		}
		if _, err := store.Get(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("a failed create leaves no event behind", func(t *testing.T) {
		item, e := newItem(t, "00000000-0000-0000-0000-000000000001", "10000000-0000-0000-0000-000000000099")
		if err := store.Create(ctx, item, e); err == nil {
			t.Fatal("duplicate item id must fail")
		}
		n, err := store.PublishPending(ctx, 100, func(_ context.Context, got domain.Event) error {
			if got.ID == e.ID {
				t.Errorf("event of a rolled-back create was published")
			}
			return nil
		})
		if err != nil || n != 1 {
			t.Fatalf("published %d, err %v; want the one committed event", n, err)
		}
	})

	t.Run("relays never publish the same event twice", func(t *testing.T) {
		for i := range 20 {
			item, e := newItem(t, idN("2", i), idN("3", i))
			if err := store.Create(ctx, item, e); err != nil {
				t.Fatal(err)
			}
		}
		var mu sync.Mutex
		seen := map[string]int{}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for {
					n, err := store.PublishPending(ctx, 3, func(_ context.Context, e domain.Event) error {
						mu.Lock()
						seen[e.ID]++
						mu.Unlock()
						return nil
					})
					if err != nil {
						t.Error(err)
						return
					}
					if n == 0 {
						return
					}
				}
			})
		}
		wg.Wait()
		if len(seen) != 20 {
			t.Errorf("published %d distinct events, want 20", len(seen))
		}
		for id, n := range seen {
			if n != 1 {
				t.Errorf("event %s published %d times", id, n)
			}
		}
	})

	t.Run("a failed publish keeps the event pending", func(t *testing.T) {
		item, e := newItem(t, idN("4", 0), idN("5", 0))
		if err := store.Create(ctx, item, e); err != nil {
			t.Fatal(err)
		}
		if _, err := store.PublishPending(ctx, 10, func(context.Context, domain.Event) error {
			return errors.New("bus down")
		}); err == nil {
			t.Fatal("want error")
		}
		n, err := store.PublishPending(ctx, 10, func(context.Context, domain.Event) error { return nil })
		if err != nil || n != 1 {
			t.Fatalf("published %d, err %v; want the retried event", n, err)
		}
	})

	t.Run("projection applies each event once", func(t *testing.T) {
		for range 3 {
			if _, err := store.ApplyItemCreated(ctx, "test", idN("6", 0), "dairy"); err != nil {
				t.Fatal(err)
			}
		}
		applied, err := store.ApplyItemCreated(ctx, "other-consumer", idN("6", 0), "dairy")
		if err != nil || !applied {
			t.Fatalf("another consumer must apply the same event: applied=%v err=%v", applied, err)
		}
		n, err := store.CategoryCount(ctx, "dairy")
		if err != nil {
			t.Fatal(err)
		}
		if n != 2 {
			t.Errorf("dairy = %d, want 2 (once per consumer)", n)
		}
	})
}

func idN(prefix string, n int) string {
	const base = "00000000-0000-0000-0000-000000000000"
	s := []byte(base)
	s[0] = prefix[0]
	digits := []byte{byte('0' + n/10%10), byte('0' + n%10)}
	copy(s[len(s)-2:], digits)
	return string(s)
}
