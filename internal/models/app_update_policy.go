package models

import "time"

// AppUpdatePolicy is the per-platform, admin-managed app update policy.
type AppUpdatePolicy struct {
	Platform                      string
	MinBuild                      int64
	LatestBuild                   int64
	LatestVersionLabel            string
	StoreURL                      string
	Message                       string
	ForceUpdate                   bool
	ShorebirdEnabled              bool
	BlockShorebirdWhenStoreUpdate bool
	PatchBetaRolloutPercent       int32
	CheckIntervalMinutes          int32
	UpdatedAt                     time.Time
	UpdatedBy                     string
}
