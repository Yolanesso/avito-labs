package trip

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
)

var ErrValidation = errors.New("validation failed")

func ValidateCoordinates(p Coordinates) error {
	if math.IsNaN(p.Latitude) || math.IsInf(p.Latitude, 0) ||
		math.IsNaN(p.Longitude) || math.IsInf(p.Longitude, 0) ||
		p.Latitude < -90 || p.Latitude > 90 || p.Longitude < -180 || p.Longitude > 180 {
		return fmt.Errorf("%w: coordinates out of range", ErrValidation)
	}
	return nil
}

func ValidatePosition(p Position, now time.Time) error {
	if p.TripID == uuid.Nil || p.RecordedAt.IsZero() {
		return fmt.Errorf("%w: trip_id and recorded_at are required", ErrValidation)
	}
	if p.RecordedAt.After(now.Add(time.Minute)) {
		return fmt.Errorf("%w: recorded_at is more than one minute in the future", ErrValidation)
	}
	return ValidateCoordinates(p.Coordinates)
}
