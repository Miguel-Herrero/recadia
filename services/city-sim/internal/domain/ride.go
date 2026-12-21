package domain

import "time"

// Leg is a courier riding in a straight line from one place to another.
type Leg struct {
	From, To Point
	Start    time.Time
	Duration time.Duration // real time the ride takes
}

// At is where the courier is at a moment: still at the start before it, at the end after it.
func (l Leg) At(now time.Time) Point {
	if l.Duration <= 0 {
		return l.To
	}
	return Lerp(l.From, l.To, float64(now.Sub(l.Start))/float64(l.Duration))
}

// RideTime is how long a courier takes to ride between two places in real time: the distance at
// its speed, in simulated time, divided by how much faster than life the evening is played.
func RideTime(from, to Point, speedMS, simSpeed float64) time.Duration {
	return time.Duration(DistanceM(from, to) / speedMS / simSpeed * float64(time.Second))
}

// WallTime turns a simulated duration into the real time it takes at a given speed.
func WallTime(sim time.Duration, simSpeed float64) time.Duration {
	return time.Duration(float64(sim) / simSpeed)
}
