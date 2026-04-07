package discoverysettings

import (
	"errors"
	"time"
)

const DefaultGigRadiusKM int32 = 50

var (
	ErrInvalidGigRadius = errors.New("invalid gig radius")
	allowedGigRadiusKM  = map[int32]struct{}{
		25:  {},
		50:  {},
		75:  {},
		100: {},
		125: {},
		150: {},
		175: {},
		200: {},
	}
)

type Settings struct {
	ShowOnlyNearbyGigs bool
	GigRadiusKM        int32
	UpdatedAt          time.Time
}

func DefaultSettings() Settings {
	return Settings{
		ShowOnlyNearbyGigs: false,
		GigRadiusKM:        DefaultGigRadiusKM,
	}
}

func IsAllowedGigRadiusKM(radiusKM int32) bool {
	_, ok := allowedGigRadiusKM[radiusKM]
	return ok
}

func AllowedGigRadiusKM() []int32 {
	return []int32{25, 50, 75, 100, 125, 150, 175, 200}
}
