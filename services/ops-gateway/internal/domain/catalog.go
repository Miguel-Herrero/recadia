// Package domain holds what the gateway is: a catalog of named read operations, who may call
// them and why, how personal data is masked, and what an answer looks like. No I/O.
package domain

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Errors a call can end in. Adapters map them to a status; none carries data.
var (
	ErrRefused          = errors.New("refused")
	ErrUnknownOperation = errors.New("unknown operation")
	ErrInvalid          = errors.New("invalid arguments")
	ErrNotFound         = errors.New("not found")
	ErrUnavailable      = errors.New("data source unavailable")
	ErrAudit            = errors.New("audit log unavailable")
)

// Operation names. They are the whole surface: there is no free query.
const (
	GetOrder           = "get_order"
	ListOrdersInState  = "list_orders_in_state_longer_than"
	GetDispatchHistory = "get_dispatch_history"
)

// OrderStates are the states of an order, as the orders service defines them.
var OrderStates = []string{"placed", "accepted", "preparing", "picked_up", "delivered", "cancelled"}

// ParamKind says how an argument is validated.
type ParamKind string

// The kinds of argument. Each accepts a narrow shape, so an argument cannot carry anything else.
const (
	KindOrderID  ParamKind = "order_id"
	KindState    ParamKind = "state"
	KindDuration ParamKind = "duration"
	KindCity     ParamKind = "city"
	KindCount    ParamKind = "count"
)

// Param is one argument of an operation.
type Param struct {
	Name        string
	Description string
	Kind        ParamKind
	Required    bool
}

// Operation is one question an agent may ask.
type Operation struct {
	Name        string
	Description string
	Params      []Param
	// MaxRows and TimeLimit are the operation's own limits: an answer over either is cut.
	MaxRows   int
	TimeLimit time.Duration
}

// Catalog is the list of operations. HTTP and MCP both serve this one value.
type Catalog []Operation

// DefaultCatalog is what the gateway offers.
func DefaultCatalog() Catalog {
	return Catalog{
		{
			Name: GetOrder,
			Description: "One order and the states it went through, with the time of each change. " +
				"The customer reference is a stable pseudonym, the drop-off is an area about a kilometre wide, " +
				"and free text is not shown.",
			Params:  []Param{{Name: "order_id", Description: "Id of the order.", Kind: KindOrderID, Required: true}},
			MaxRows: 50, TimeLimit: 3 * time.Second,
		},
		{
			Name: ListOrdersInState,
			Description: "Orders that have been in one state for longer than a given time, oldest first. " +
				"Answers 'which orders are stuck'.",
			Params: []Param{
				{Name: "state", Description: "One of: " + strings.Join(OrderStates, ", ") + ".", Kind: KindState, Required: true},
				{Name: "older_than", Description: "How long, as a duration such as 15m or 2h (1s to 720h).", Kind: KindDuration, Required: true},
				{Name: "city", Description: "Only orders of this city, e.g. madrid.", Kind: KindCity},
				{Name: "limit", Description: "Fewer rows than the operation's maximum.", Kind: KindCount},
			},
			MaxRows: 100, TimeLimit: 5 * time.Second,
		},
		{
			Name: GetDispatchHistory,
			Description: "What dispatch did with one order: when it was accepted, each offer to a courier and its outcome, " +
				"and whether it was assigned. Couriers are stable pseudonyms.",
			Params:  []Param{{Name: "order_id", Description: "Id of the order.", Kind: KindOrderID, Required: true}},
			MaxRows: 100, TimeLimit: 3 * time.Second,
		},
	}
}

// Find returns the operation called name.
func (c Catalog) Find(name string) (Operation, bool) {
	for _, op := range c {
		if op.Name == name {
			return op, true
		}
	}
	return Operation{}, false
}

// Names lists the operations' names, sorted.
func (c Catalog) Names() []string {
	names := make([]string, 0, len(c))
	for _, op := range c {
		names = append(names, op.Name)
	}
	sort.Strings(names)
	return names
}

// LongestTimeLimit is the most time any operation of the catalog may take.
func (c Catalog) LongestTimeLimit() time.Duration {
	var longest time.Duration
	for _, op := range c {
		longest = max(longest, op.TimeLimit)
	}
	return longest
}

// Capped returns the catalog with every limit lowered to at most maxRows and timeLimit. A zero
// leaves that limit as it is. It can only tighten: the operator cannot loosen a limit.
func (c Catalog) Capped(maxRows int, timeLimit time.Duration) Catalog {
	out := make(Catalog, len(c))
	for i, op := range c {
		if maxRows > 0 && maxRows < op.MaxRows {
			op.MaxRows = maxRows
		}
		if timeLimit > 0 && timeLimit < op.TimeLimit {
			op.TimeLimit = timeLimit
		}
		out[i] = op
	}
	return out
}

// Args are the validated arguments of a call. Fields an operation does not use stay zero.
type Args struct {
	OrderID   string
	State     string
	OlderThan time.Duration
	City      string
	Limit     int
}

var (
	orderIDRE = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	cityRE    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,63}$`)
)

const (
	minOlderThan = time.Second
	maxOlderThan = 720 * time.Hour
)

// Parse checks raw against the operation's parameters: every required one present, none unknown,
// each of the shape its kind allows.
func (op Operation) Parse(raw map[string]any) (Args, error) {
	var a Args
	known := map[string]Param{}
	for _, p := range op.Params {
		known[p.Name] = p
	}
	for name := range raw {
		if _, ok := known[name]; !ok {
			// The name is not echoed: the error is written to the audit log, and a caller must not be
			// able to store free text there through an argument name.
			names := make([]string, 0, len(op.Params))
			for _, p := range op.Params {
				names = append(names, p.Name)
			}
			return Args{}, fmt.Errorf("%w: %s takes only these arguments: %s", ErrInvalid, op.Name, strings.Join(names, ", "))
		}
	}
	for _, p := range op.Params {
		v, present := raw[p.Name]
		if !present || v == nil {
			if p.Required {
				return Args{}, fmt.Errorf("%w: %q is required", ErrInvalid, p.Name)
			}
			continue
		}
		if err := a.set(p, v, op.MaxRows); err != nil {
			return Args{}, fmt.Errorf("%w: %q %s", ErrInvalid, p.Name, err.Error())
		}
	}
	return a, nil
}

func (a *Args) set(p Param, v any, maxRows int) error {
	if p.Kind == KindCount {
		n, ok := v.(float64)
		if !ok || n != float64(int(n)) || n < 1 || int(n) > maxRows {
			return fmt.Errorf("must be a whole number from 1 to %d", maxRows)
		}
		a.Limit = int(n)
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return errors.New("must be a string")
	}
	switch p.Kind {
	case KindOrderID:
		if !orderIDRE.MatchString(s) {
			return errors.New("must be an order id: letters, digits and dashes, up to 64")
		}
		a.OrderID = s
	case KindState:
		for _, st := range OrderStates {
			if s == st {
				a.State = s
				return nil
			}
		}
		return errors.New("must be one of " + strings.Join(OrderStates, ", "))
	case KindDuration:
		d, err := time.ParseDuration(s)
		if err != nil || d < minOlderThan || d > maxOlderThan {
			return errors.New("must be a duration such as 15m or 2h, from 1s to 720h")
		}
		a.OlderThan = d
	case KindCity:
		if !cityRE.MatchString(s) {
			return errors.New("must be a city name in lower case, such as madrid")
		}
		a.City = s
	case KindCount:
		// Handled above: the number has to be checked before the value is read as a string.
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// Truncate shortens s to at most n bytes for storage in the audit log.
func Truncate(s string, n int) string { return truncate(s, n) }
