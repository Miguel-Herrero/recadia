package app

import (
	"context"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
)

// runners holds the implementation of each operation of the catalog. Each asks the reader one
// fixed question and masks what comes back.
func runners() map[string]runner {
	return map[string]runner{
		domain.GetOrder:           getOrder,
		domain.ListOrdersInState:  listOrdersInState,
		domain.GetDispatchHistory: getDispatchHistory,
	}
}

func getOrder(ctx context.Context, g *Gateway, a domain.Args, limit int) ([]domain.Row, error) {
	o, err := g.reader.Order(ctx, a.OrderID)
	if err != nil {
		return nil, err
	}
	// The order is one row; the history gets the rest, and one more so that a cut is noticed.
	history, err := g.reader.OrderHistory(ctx, a.OrderID, limit)
	if err != nil {
		return nil, err
	}
	rows := []domain.Row{g.masker.OrderRow(o)}
	for _, s := range history {
		rows = append(rows, g.masker.StateChangeRow(s))
	}
	return rows, nil
}

func listOrdersInState(ctx context.Context, g *Gateway, a domain.Args, limit int) ([]domain.Row, error) {
	now := g.now()
	orders, err := g.reader.OrdersInState(ctx, a.State, now.Add(-a.OlderThan), a.City, limit+1)
	if err != nil {
		return nil, err
	}
	rows := make([]domain.Row, 0, len(orders))
	for _, o := range orders {
		rows = append(rows, g.masker.StuckRow(o, now))
	}
	return rows, nil
}

func getDispatchHistory(ctx context.Context, g *Gateway, a domain.Args, limit int) ([]domain.Row, error) {
	d, err := g.reader.DispatchOrder(ctx, a.OrderID)
	if err != nil {
		return nil, err
	}
	offers, err := g.reader.Offers(ctx, a.OrderID, limit)
	if err != nil {
		return nil, err
	}
	rows := []domain.Row{g.masker.DispatchRow(d)}
	for _, o := range offers {
		rows = append(rows, g.masker.OfferRow(o))
	}
	return rows, nil
}
