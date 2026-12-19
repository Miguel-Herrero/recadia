package domain

// The domain must not know about adapters: this import is the violation.
import "example.com/fixture/internal/adapters/memory"

type Order struct{ ID string }

var _ = memory.Orders{}
