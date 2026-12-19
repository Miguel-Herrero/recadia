package app

import (
	"example.com/fixture/internal/domain"
	"example.com/fixture/internal/ports"
)

type Service struct{ Orders ports.Orders }

func (s Service) Place(id string) error { return s.Orders.Save(domain.Order{ID: id}) }
