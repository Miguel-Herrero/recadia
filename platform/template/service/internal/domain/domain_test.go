package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/domain"
)

func TestNewItem(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 123456789, time.FixedZone("CET", 3600))
	tests := []struct {
		name, itemName, category string
		id                       domain.ItemID
		wantErr                  bool
		wantCategory             string
	}{
		{name: "valid", id: "i1", itemName: "  Bread ", category: "bakery", wantCategory: "bakery"},
		{name: "no category falls back", id: "i1", itemName: "Bread", wantCategory: domain.UncategorizedCategory},
		{name: "empty id", itemName: "Bread", wantErr: true},
		{name: "blank name", id: "i1", itemName: "   ", wantErr: true},
		{name: "name too long", id: "i1", itemName: strings.Repeat("é", 101), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := domain.NewItem(tt.id, tt.itemName, tt.category, now)
			if tt.wantErr {
				if !errors.Is(err, domain.ErrInvalid) {
					t.Fatalf("err = %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != strings.TrimSpace(tt.itemName) || got.Category != tt.wantCategory {
				t.Errorf("got %+v", got)
			}
			if got.CreatedAt.Location() != time.UTC || got.CreatedAt.Nanosecond()%1000 != 0 {
				t.Errorf("CreatedAt must be UTC with microsecond precision: %v", got.CreatedAt)
			}
		})
	}
}

func TestItemCreatedRoundTrip(t *testing.T) {
	item, err := domain.NewItem("i1", "Bread", "bakery", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e, err := domain.NewItemCreated("e1", item)
	if err != nil {
		t.Fatal(err)
	}
	p, err := domain.ParseItemCreated(e)
	if err != nil {
		t.Fatal(err)
	}
	if p.ItemID != item.ID || p.Category != "bakery" {
		t.Errorf("payload = %+v", p)
	}

	e.Type = "something.else.v1"
	if _, err := domain.ParseItemCreated(e); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("wrong type: err = %v, want ErrInvalid", err)
	}
	if _, err := domain.ParseItemCreated(domain.Event{Type: domain.ItemCreatedType, Payload: []byte("{")}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad payload: err = %v, want ErrInvalid", err)
	}
}
