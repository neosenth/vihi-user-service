package models

import "time"

// AppUpdatePolicy is the per-platform, admin-managed app update policy. Slimmed
// to the three knobs that drive the directive; delivery/cosmetic settings are
// server-side constants (see service.ResolveAppConfig).
type AppUpdatePolicy struct {
	Platform    string
	MinBuild    int64
	LatestBuild int64
	ForceUpdate bool
	UpdatedAt   time.Time
	UpdatedBy   string
}
