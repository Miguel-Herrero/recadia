package ports

import "example.com/fixture/internal/domain"

type Orders interface{ Save(domain.Order) error }
