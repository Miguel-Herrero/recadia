// Package domain holds the entities and their invariants. It does no I/O.
//
// Item is a placeholder entity: replace it with the service's own.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrInvalid marks input that breaks an invariant. Callers map it to a client error.
	ErrInvalid = errors.New("invalid")
	// ErrNotFound marks a lookup with no result.
	ErrNotFound = errors.New("not found")
)

const (
	maxNameLength = 100
	// UncategorizedCategory is used when the categorization provider cannot answer.
	UncategorizedCategory = "uncategorized"
)

// ItemID identifies an item.
type ItemID string

// Item is the example entity.
type Item struct {
	ID        ItemID
	Name      string
	Category  string
	CreatedAt time.Time
}

// NewItem validates and builds an item.
func NewItem(id ItemID, name, category string, createdAt time.Time) (Item, error) {
	name = strings.TrimSpace(name)
	switch {
	case id == "":
		return Item{}, fmt.Errorf("%w: empty id", ErrInvalid)
	case name == "":
		return Item{}, fmt.Errorf("%w: empty name", ErrInvalid)
	case utf8.RuneCountInString(name) > maxNameLength:
		return Item{}, fmt.Errorf("%w: name longer than %d characters", ErrInvalid, maxNameLength)
	}
	if category == "" {
		category = UncategorizedCategory
	}
	// Microseconds: what the database keeps. MySQL rounds, not truncates, extra digits.
	return Item{ID: id, Name: name, Category: category, CreatedAt: createdAt.UTC().Truncate(time.Microsecond)}, nil
}
