package main

import (
	"example.com/fixture/internal/app"
	"example.com/fixture/internal/domain"
)

type store struct{}

func (store) Save(string) error { return nil }

func main() { _ = domain.Order{}; _ = app.Service{Orders: store{}}.Place("1") }
