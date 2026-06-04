package discoverysettings

import (
	"errors"
	"time"
)

const DefaultGigRadiusKM int32 = 15

var (
	ErrInvalidGigRadius = errors.New("invalid gig radius")
	allowedGigRadiusKM  = map[int32]struct{}{
		1:  {},
		5:  {},
		10: {},
		15: {},
		25: {},
		50: {},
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
	return []int32{1, 5, 10, 15, 25, 50}
}

func NormalizeGigRadiusKM(radiusKM int32) int32 {
	if radiusKM <= 0 {
		return DefaultGigRadiusKM
	}
	if IsAllowedGigRadiusKM(radiusKM) {
		return radiusKM
	}

	closest := DefaultGigRadiusKM
	closestDistance := absInt32(closest - radiusKM)
	for _, option := range AllowedGigRadiusKM() {
		optionDistance := absInt32(option - radiusKM)
		if optionDistance < closestDistance || (optionDistance == closestDistance && option > closest) {
			closest = option
			closestDistance = optionDistance
		}
	}
	return closest
}

func NormalizeSettings(settings Settings) Settings {
	settings.GigRadiusKM = NormalizeGigRadiusKM(settings.GigRadiusKM)
	return settings
}

func absInt32(value int32) int32 {
	if value < 0 {
		return -value
	}
	return value
}
