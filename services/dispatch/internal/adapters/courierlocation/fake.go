package courierlocation

import (
	"context"
	"math"
	"sort"
	"sync"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

// Fake is an in-memory ports.Couriers for tests: couriers are placed on the
// map and Nearby answers by distance, like the real service. It is safe for
// concurrent use.
type Fake struct {
	mu       sync.Mutex
	couriers map[domain.CourierID]domain.Point
	// Err, when set, is returned by Nearby.
	Err error
}

// Place puts a courier at p, or moves it.
func (f *Fake) Place(id domain.CourierID, p domain.Point) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.couriers == nil {
		f.couriers = map[domain.CourierID]domain.Point{}
	}
	f.couriers[id] = p
}

// Nearby returns the couriers within radiusMeters of p, nearest first.
func (f *Fake) Nearby(_ context.Context, p domain.Point, radiusMeters float64, limit int) ([]domain.Candidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	var found []domain.Candidate
	for id, at := range f.couriers {
		if d := distance(p, at); d <= radiusMeters {
			found = append(found, domain.Candidate{CourierID: id, Distance: d})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Distance != found[j].Distance {
			return found[i].Distance < found[j].Distance
		}
		return found[i].CourierID < found[j].CourierID
	})
	if len(found) > limit {
		found = found[:limit]
	}
	return found, nil
}

// distance is the great-circle distance in metres.
func distance(a, b domain.Point) float64 {
	const earth = 6371000.0
	rad := math.Pi / 180
	dLat, dLng := (b.Lat-a.Lat)*rad, (b.Lng-a.Lng)*rad
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(a.Lat*rad)*math.Cos(b.Lat*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * earth * math.Asin(math.Sqrt(h))
}
