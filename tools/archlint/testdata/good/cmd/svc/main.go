package main

import (
	"example.com/fixture/internal/adapters/memory"
	"example.com/fixture/internal/app"
)

func main() { _ = app.Service{Orders: &memory.Orders{}}.Place("1") }
