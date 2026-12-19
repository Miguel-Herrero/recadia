package memory

import "example.com/fixture/internal/domain"

type Orders struct{ items []domain.Order }

func (o *Orders) Save(x domain.Order) error { o.items = append(o.items, x); return nil }
