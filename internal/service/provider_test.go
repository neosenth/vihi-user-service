package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"
)

func seedUser(t *testing.T, svc *UserService, username string) *models.User {
	t.Helper()
	u := &models.User{
		ID:        uuid.New(),
		Username:  username,
		Role:      models.RoleUser,
		Verified:  true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	require.NoError(t, svc.userRepo.Create(context.Background(), u))
	return u
}

func ptrF64(v float64) *float64 { return &v }
func ptrI32(v int32) *int32     { return &v }
func ptrStr(v string) *string   { return &v }

func TestListProvidersForService_FiltersSortsAndPaginates(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()

	pkgRepo := NewFakeServicePackageRepo()
	svc.SetProviderAccountDependencies(
		NewFakeProviderProfileRepo(), pkgRepo,
		NewFakeSavedProviderRepo(), NewFakeClientAddressRepo(),
	)

	near := seedUser(t, svc, "pro_near")
	far := seedUser(t, svc, "pro_far")
	off := seedUser(t, svc, "pro_off")

	// near + far accept bookings; off is soft-paused (visible, sorts last).
	// off gets a real radius so geo coverage keeps it in — the point under test
	// is that pausing alone never hides a pro.
	pkgRepo.Profiles = map[uuid.UUID]*models.ProviderProfile{
		near.ID: {UserID: near.ID, Status: models.ProviderStatusLive, AcceptingBookings: true, ServiceAreaCenterLat: ptrF64(12.9716), ServiceAreaCenterLng: ptrF64(77.5946)},
		far.ID:  {UserID: far.ID, Status: models.ProviderStatusLive, AcceptingBookings: true, ServiceAreaCenterLat: ptrF64(13.35), ServiceAreaCenterLng: ptrF64(77.90)},
		off.ID:  {UserID: off.ID, Status: models.ProviderStatusLive, AcceptingBookings: false, ServiceAreaCenterLat: ptrF64(12.9716), ServiceAreaCenterLng: ptrF64(77.5946), ServiceAreaRadiusKm: ptrI32(25)},
	}

	seedPkg := func(provider uuid.UUID, subcat string, price int64) {
		_, err := pkgRepo.Upsert(ctx, &models.ServicePackage{
			ID: uuid.New(), ProviderID: provider, CategoryID: "salon", SubcategoryID: subcat,
			Title: "Facial", PriceMinor: price, Currency: "INR", DurationMinutes: 60, Active: true,
		})
		require.NoError(t, err)
	}
	seedPkg(near.ID, "salon-facial", 90000)
	seedPkg(far.ID, "salon-facial", 80000)
	seedPkg(off.ID, "salon-facial", 70000)  // soft-paused → included, sorts last
	seedPkg(near.ID, "salon-waxing", 50000) // different subcategory → excluded

	// Accepting pros first (nearest first among them); the soft-paused pro is
	// still visible but sinks to the bottom despite being 0 km away.
	offers, total, err := svc.ListProvidersForService(ctx, "salon-facial", 12.9716, 77.5946, 0, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, offers, 3)
	assert.Equal(t, near.ID, offers[0].User.ID)
	assert.Equal(t, far.ID, offers[1].User.ID)
	assert.Equal(t, off.ID, offers[2].User.ID)
	assert.Less(t, offers[0].DistanceKm, offers[1].DistanceKm)
	assert.Equal(t, "salon-facial", offers[0].Package.SubcategoryID)

	// The caller's radius_km is IGNORED (coverage is per-provider now): a tight
	// request radius still returns all three.
	both, bothTotal, err := svc.ListProvidersForService(ctx, "salon-facial", 12.9716, 77.5946, 5, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 3, bothTotal)
	require.Len(t, both, 3)

	// Pagination: total reflects all matches, page returns one.
	page1, totalPaged, err := svc.ListProvidersForService(ctx, "salon-facial", 12.9716, 77.5946, 0, 1, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 3, totalPaged)
	require.Len(t, page1, 1)
	assert.Equal(t, near.ID, page1[0].User.ID)

	// Per-provider radius IS the coverage gate: give far a tight radius that does
	// NOT reach the query point (~53 km away) → far is excluded; near's wide
	// radius keeps it in, and the covered-but-paused pro stays listed last.
	pkgRepo.Profiles[near.ID].ServiceAreaRadiusKm = ptrI32(25)
	pkgRepo.Profiles[far.ID].ServiceAreaRadiusKm = ptrI32(10)
	within, totalWithin, err := svc.ListProvidersForService(ctx, "salon-facial", 12.9716, 77.5946, 0, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 2, totalWithin)
	require.Len(t, within, 2)
	assert.Equal(t, near.ID, within[0].User.ID)
	assert.Equal(t, off.ID, within[1].User.ID)
}

// A provider who authored a city + radius without a map pin persists a (0,0)
// center (applyServiceArea fills all fields). The (0,0) sentinel must NOT be
// treated as a real coordinate — otherwise the haversine gate would place them
// ~8,700 km from every user and silently hide them. They must fall back to
// city-level coverage with a 0 (unknown) distance.
func TestListProvidersForService_SentinelCenterUsesCityFallback(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()

	pkgRepo := NewFakeServicePackageRepo()
	svc.SetProviderAccountDependencies(
		NewFakeProviderProfileRepo(), pkgRepo,
		NewFakeSavedProviderRepo(), NewFakeClientAddressRepo(),
	)

	cityOnly := seedUser(t, svc, "pro_city_only")
	pkgRepo.Profiles = map[uuid.UUID]*models.ProviderProfile{
		cityOnly.ID: {
			UserID: cityOnly.ID, Status: models.ProviderStatusLive, AcceptingBookings: true,
			ServiceAreaCity:      ptrStr("Bengaluru"),
			ServiceAreaCenterLat: ptrF64(0), ServiceAreaCenterLng: ptrF64(0), // (0,0) sentinel
			ServiceAreaRadiusKm:  ptrI32(10),
		},
	}
	_, err := pkgRepo.Upsert(ctx, &models.ServicePackage{
		ID: uuid.New(), ProviderID: cityOnly.ID, CategoryID: "salon", SubcategoryID: "salon-facial",
		Title: "Facial", PriceMinor: 90000, Currency: "INR", DurationMinutes: 60, Active: true,
	})
	require.NoError(t, err)

	offers, total, err := svc.ListProvidersForService(ctx, "salon-facial", 12.9716, 77.5946, 0, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, offers, 1)
	assert.Equal(t, cityOnly.ID, offers[0].User.ID)
	assert.Equal(t, 0.0, offers[0].DistanceKm, "sentinel center must not yield a garbage distance")
}

func TestBecomeProvider_FirstCallStartsOnboarding(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro1")

	profile, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{})
	require.NoError(t, err)
	require.NotNil(t, profile)
	assert.Equal(t, models.ProviderStatusOnboarding, profile.Status)
	assert.False(t, profile.PayoutReady)

	// Round-trip via GetMyProviderProfile.
	got, err := svc.GetMyProviderProfile(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.UserID)
	assert.Equal(t, models.ProviderStatusOnboarding, got.Status)
}

func TestBecomeProvider_CompleteDraftStaysOnboardingUntilSubmit(t *testing.T) {
	svc := mustNewUserService(t)
	svc.SetVerificationResolver(&fakeVerificationResolver{selfie: true, govID: true})
	ctx := context.Background()
	user := seedUser(t, svc, "pro2")

	// A complete profile no longer auto-promotes: drafts stay ONBOARDING until the
	// user explicitly submits (the identity-verified SubmitProviderApplication).
	profile, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{
		CategoryIDs: []string{"cat-1", "cat-2"},
		ServiceArea: &ServiceAreaInput{City: "Pune", CenterLat: 18.5, CenterLng: 73.8, RadiusKm: 20},
		Headline:    "Best decorations",
	})
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusOnboarding, profile.Status)

	// Submit (verified) → PENDING_REVIEW.
	submitted, err := svc.SubmitProviderApplication(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusPendingReview, submitted.Status)

	// Admin approval promotes pending -> live.
	row, err := svc.StaffModerateProvider(ctx, user.ID, StaffProviderActionApprove, "looks good")
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusLive, row.Profile.Status)
	require.NotNil(t, row.Profile.StatusReason)
	assert.Equal(t, "looks good", *row.Profile.StatusReason)
}

func TestSubmitProviderApplication_Gates(t *testing.T) {
	ctx := context.Background()

	// Incomplete profile → InvalidArgument (requirement detail), regardless of verification.
	t.Run("incomplete profile", func(t *testing.T) {
		svc := mustNewUserService(t)
		svc.SetVerificationResolver(&fakeVerificationResolver{selfie: true, govID: true})
		user := seedUser(t, svc, "sub_incomplete")
		_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{Headline: "x"}) // no category/area
		require.NoError(t, err)
		_, err = svc.SubmitProviderApplication(ctx, user.ID)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	// Complete but only selfie verified → blocked on the Aadhaar requirement.
	t.Run("aadhaar missing", func(t *testing.T) {
		svc := mustNewUserService(t)
		svc.SetVerificationResolver(&fakeVerificationResolver{selfie: true, govID: false})
		user := seedUser(t, svc, "sub_noaadhaar")
		_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{
			CategoryIDs: []string{"cat-1"}, ServiceArea: &ServiceAreaInput{City: "Pune", RadiusKm: 10}, Headline: "ok",
		})
		require.NoError(t, err)
		_, err = svc.SubmitProviderApplication(ctx, user.ID)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	// Fully verified + complete → PENDING_REVIEW.
	t.Run("verified and complete", func(t *testing.T) {
		svc := mustNewUserService(t)
		svc.SetVerificationResolver(&fakeVerificationResolver{selfie: true, govID: true})
		user := seedUser(t, svc, "sub_ok")
		_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{
			CategoryIDs: []string{"cat-1"}, ServiceArea: &ServiceAreaInput{City: "Pune", RadiusKm: 10}, Headline: "ok",
		})
		require.NoError(t, err)
		got, err := svc.SubmitProviderApplication(ctx, user.ID)
		require.NoError(t, err)
		assert.Equal(t, models.ProviderStatusPendingReview, got.Status)
	})
}

func TestBecomeProvider_Idempotent(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro3")

	first, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{Headline: "first"})
	require.NoError(t, err)

	// Second call with different input returns the existing profile unchanged.
	second, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{Headline: "second"})
	require.NoError(t, err)
	assert.Equal(t, first.Headline, second.Headline)
}

func TestUpsertProviderProfile_RequiresBecomeProviderFirst(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro4")

	_, err := svc.UpsertProviderProfile(ctx, user.ID, ProviderProfileInput{Headline: "x"})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUpsertProviderProfile_CompletingDraftStaysOnboarding(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro5")

	_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{})
	require.NoError(t, err)

	// Completing the profile via an edit does NOT auto-submit: it stays ONBOARDING
	// (promotion to PENDING_REVIEW is the explicit SubmitProviderApplication step).
	updated, err := svc.UpsertProviderProfile(ctx, user.ID, ProviderProfileInput{
		CategoryIDs: []string{"cat-9"},
		ServiceArea: &ServiceAreaInput{City: "Mumbai", RadiusKm: 10},
		Headline:    "Live now",
		BioLong:     "long bio",
	})
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusOnboarding, updated.Status)
	assert.Equal(t, "Live now", updated.Headline)
	assert.Equal(t, "long bio", updated.BioLong)
}

func TestUpsertProviderProfile_DoesNotRegateLiveProvider(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro5b")

	_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{
		CategoryIDs: []string{"cat-1"},
		ServiceArea: &ServiceAreaInput{City: "Mumbai", RadiusKm: 10},
	})
	require.NoError(t, err)
	_, err = svc.StaffModerateProvider(ctx, user.ID, StaffProviderActionApprove, "ok")
	require.NoError(t, err)

	// An approved (LIVE) provider editing their profile stays LIVE (no re-gate).
	updated, err := svc.UpsertProviderProfile(ctx, user.ID, ProviderProfileInput{
		CategoryIDs: []string{"cat-1", "cat-2"},
		ServiceArea: &ServiceAreaInput{City: "Mumbai", RadiusKm: 15},
		Headline:    "Updated headline",
	})
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusLive, updated.Status)
}

func TestServicePackage_UpsertAndList(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro6")

	pkg := &models.ServicePackage{
		CategoryID:      "cat-1",
		SubcategoryID:   "sub-1",
		Title:           "Bridal Makeup",
		PriceMinor:      500000,
		Currency:        "INR",
		DurationMinutes: 90,
		Perks:           []string{"Pro kit", "Trial"},
		Active:          true,
	}
	saved, err := svc.UpsertServicePackage(ctx, user.ID, pkg)
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, saved.ID)
	assert.Equal(t, user.ID, saved.ProviderID)
	assert.Equal(t, "sub-1", saved.SubcategoryID)
	assert.EqualValues(t, 90, saved.DurationMinutes)
	assert.Equal(t, []string{"Pro kit", "Trial"}, saved.Perks)

	// Update the same package.
	saved.Title = "Birthday Decor Deluxe"
	saved.PriceMinor = 750000
	updated, err := svc.UpsertServicePackage(ctx, user.ID, saved)
	require.NoError(t, err)
	assert.Equal(t, "Birthday Decor Deluxe", updated.Title)

	list, err := svc.ListMyServicePackages(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "Birthday Decor Deluxe", list[0].Title)
	assert.EqualValues(t, 750000, list[0].PriceMinor)
}

func TestServicePackage_DeleteOnlyOwn(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	owner := seedUser(t, svc, "owner")
	other := seedUser(t, svc, "other")

	saved, err := svc.UpsertServicePackage(ctx, owner.ID, &models.ServicePackage{Title: "p", SubcategoryID: "sub-1", DurationMinutes: 30})
	require.NoError(t, err)

	// Another provider can't delete it.
	err = svc.DeleteServicePackage(ctx, other.ID, saved.ID)
	require.ErrorIs(t, err, errutil.ErrNotFound)

	// Owner can.
	require.NoError(t, svc.DeleteServicePackage(ctx, owner.ID, saved.ID))
	list, err := svc.ListMyServicePackages(ctx, owner.ID)
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestSetAcceptingBookings_Toggles(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro-avail")
	_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{
		CategoryIDs: []string{"hair"},
		ServiceArea: &ServiceAreaInput{City: "Bengaluru", CenterLat: 12.97, CenterLng: 77.59, RadiusKm: 30},
	})
	require.NoError(t, err)

	updated, err := svc.SetAcceptingBookings(ctx, user.ID, true)
	require.NoError(t, err)
	assert.True(t, updated.AcceptingBookings)

	updated, err = svc.SetAcceptingBookings(ctx, user.ID, false)
	require.NoError(t, err)
	assert.False(t, updated.AcceptingBookings)
}

func TestCheckServiceability_InsideAndOutside(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()

	// Inside the seeded Bengaluru area (MG Road).
	in, err := svc.CheckServiceability(ctx, 12.9756, 77.6068)
	require.NoError(t, err)
	assert.True(t, in.Serviced)
	assert.Equal(t, "Bengaluru", in.City)
	assert.NotEmpty(t, in.AreaID)

	// Far outside (Delhi) — not serviced, nearest area reported, no match id.
	out, err := svc.CheckServiceability(ctx, 28.6139, 77.2090)
	require.NoError(t, err)
	assert.False(t, out.Serviced)
	assert.Empty(t, out.AreaID)
	assert.Equal(t, "Bengaluru", out.City)
}

func TestSaveProvider_AndList(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	client := seedUser(t, svc, "client1")
	provider := seedUser(t, svc, "providerA")

	require.NoError(t, svc.SaveProvider(ctx, client.ID, provider.ID))
	// Saving again is idempotent.
	require.NoError(t, svc.SaveProvider(ctx, client.ID, provider.ID))

	users, total, err := svc.ListSavedProviders(ctx, client.ID, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, users, 1)
	assert.Equal(t, provider.ID, users[0].ID)

	require.NoError(t, svc.UnsaveProvider(ctx, client.ID, provider.ID))
	users, total, err = svc.ListSavedProviders(ctx, client.ID, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 0, total)
	assert.Empty(t, users)
}

func TestSaveProvider_CannotSaveSelf(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "self")
	err := svc.SaveProvider(ctx, user.ID, user.ID)
	require.Error(t, err)
}

func TestClientAddress_UpsertListDelete(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "client2")

	a1, err := svc.UpsertAddress(ctx, user.ID, &models.ClientAddress{
		Label: "Home", Line1: "1 Main St", City: "Pune", IsDefault: true,
	})
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, a1.ID)
	assert.True(t, a1.IsDefault)

	a2, err := svc.UpsertAddress(ctx, user.ID, &models.ClientAddress{
		Label: "Work", Line1: "2 Office Rd", City: "Pune", IsDefault: true,
	})
	require.NoError(t, err)

	list, err := svc.ListAddresses(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, list, 2)

	// Only one default at a time: a2 default true should have demoted a1.
	defaults := 0
	for _, a := range list {
		if a.IsDefault {
			defaults++
		}
	}
	assert.Equal(t, 1, defaults)
	assert.Equal(t, a2.ID, list[0].ID) // default sorts first

	require.NoError(t, svc.DeleteAddress(ctx, user.ID, a1.ID))
	list, err = svc.ListAddresses(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
}

func TestClientAddress_DeleteOnlyOwn(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	owner := seedUser(t, svc, "owner2")
	other := seedUser(t, svc, "other2")

	a, err := svc.UpsertAddress(ctx, owner.ID, &models.ClientAddress{Line1: "x"})
	require.NoError(t, err)

	err = svc.DeleteAddress(ctx, other.ID, a.ID)
	require.ErrorIs(t, err, errutil.ErrNotFound)
}

func TestPurgeProviderAccountData(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "purgeme")
	provider := seedUser(t, svc, "purgeprovider")

	_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{CategoryIDs: []string{"c"}})
	require.NoError(t, err)
	_, err = svc.UpsertServicePackage(ctx, user.ID, &models.ServicePackage{Title: "p", SubcategoryID: "sub-1", DurationMinutes: 30})
	require.NoError(t, err)
	require.NoError(t, svc.SaveProvider(ctx, user.ID, provider.ID))
	_, err = svc.UpsertAddress(ctx, user.ID, &models.ClientAddress{Line1: "addr"})
	require.NoError(t, err)

	require.NoError(t, svc.purgeProviderAccountData(ctx, user.ID))

	_, err = svc.GetMyProviderProfile(ctx, user.ID)
	require.ErrorIs(t, err, errutil.ErrNotFound)
	pkgs, err := svc.ListMyServicePackages(ctx, user.ID)
	require.NoError(t, err)
	assert.Empty(t, pkgs)
	_, total, err := svc.ListSavedProviders(ctx, user.ID, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 0, total)
	addrs, err := svc.ListAddresses(ctx, user.ID)
	require.NoError(t, err)
	assert.Empty(t, addrs)
}

func TestStaffListAndGetProvider(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	a := seedUser(t, svc, "staff_pro_a")
	b := seedUser(t, svc, "staff_pro_b")

	_, err := svc.BecomeProvider(ctx, a.ID, ProviderProfileInput{Headline: "haircut hero"})
	require.NoError(t, err)
	_, err = svc.BecomeProvider(ctx, b.ID, ProviderProfileInput{Headline: "nail ninja"})
	require.NoError(t, err)

	// List all (no filter) returns both.
	rows, total, err := svc.StaffListProviders(ctx, "", "", 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	assert.Len(t, rows, 2)

	// Query matches on headline (case-insensitive).
	rows, total, err = svc.StaffListProviders(ctx, "NINJA", "", 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, rows, 1)
	assert.Equal(t, b.ID, rows[0].Profile.UserID)

	// GetProvider returns one row.
	got, err := svc.StaffGetProvider(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, a.ID, got.Profile.UserID)
	assert.Equal(t, "haircut hero", got.Profile.Headline)
}

func TestStaffModerateProvider_StatusTransitions(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "staff_mod_pro")
	_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{Headline: "moderate me"})
	require.NoError(t, err)

	// approve → live
	row, err := svc.StaffModerateProvider(ctx, user.ID, "approve", "looks good")
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusLive, row.Profile.Status)

	// suspend → suspended
	row, err = svc.StaffModerateProvider(ctx, user.ID, "suspend", "policy violation")
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusSuspended, row.Profile.Status)

	// reinstate → live
	row, err = svc.StaffModerateProvider(ctx, user.ID, "reinstate", "")
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusLive, row.Profile.Status)

	// reject → rejected, records reason + increments rejection_count
	row, err = svc.StaffModerateProvider(ctx, user.ID, "reject", "blurry selfie")
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusRejected, row.Profile.Status)
	assert.Equal(t, int32(1), row.Profile.RejectionCount)
	require.NotNil(t, row.Profile.StatusReason)
	assert.Equal(t, "blurry selfie", *row.Profile.StatusReason)

	// block → blocked
	row, err = svc.StaffModerateProvider(ctx, user.ID, "block", "repeat abuse")
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusBlocked, row.Profile.Status)

	// unblock → rejected (can resubmit again)
	row, err = svc.StaffModerateProvider(ctx, user.ID, "unblock", "")
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusRejected, row.Profile.Status)

	// unknown action → invalid argument
	_, err = svc.StaffModerateProvider(ctx, user.ID, "frobnicate", "")
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

// fakeVerificationResolver is a test double for the verification-service gate.
type fakeVerificationResolver struct {
	selfie bool
	govID  bool
	err    error
}

func (f *fakeVerificationResolver) GetUserVerificationSummary(_ context.Context, _ uuid.UUID) (*VerificationSummary, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &VerificationSummary{SelfieVerified: f.selfie, GovernmentIDVerified: f.govID}, nil
}

type fakeCatalogResolver struct {
	items map[string]*CatalogItemCaps
	err   error
}

func (f *fakeCatalogResolver) GetCatalogItem(_ context.Context, id string) (*CatalogItemCaps, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.items[id], nil
}

func TestUpsertServicePackage_EnforcesCatalogCaps(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	svc.SetProviderAccountDependencies(
		NewFakeProviderProfileRepo(), NewFakeServicePackageRepo(),
		NewFakeSavedProviderRepo(), NewFakeClientAddressRepo(),
	)
	svc.SetCatalogItemResolver(&fakeCatalogResolver{items: map[string]*CatalogItemCaps{
		"item-1": {ID: "item-1", Name: "Premium Spa", MinPriceMinor: 50000, MaxPriceMinor: 150000, DefaultDurationMinutes: 60, Active: true},
	}})
	provider := seedUser(t, svc, "pro_caps")
	itemID := "item-1"

	// Below the catalog minimum → rejected.
	_, err := svc.UpsertServicePackage(ctx, provider.ID, &models.ServicePackage{
		SubcategoryID: "sub", Title: "x", PriceMinor: 40000, Currency: "INR", DurationMinutes: 60, CatalogItemID: &itemID,
	})
	require.Error(t, err)

	// Above the catalog maximum → rejected.
	_, err = svc.UpsertServicePackage(ctx, provider.ID, &models.ServicePackage{
		SubcategoryID: "sub", Title: "x", PriceMinor: 200000, Currency: "INR", DurationMinutes: 60, CatalogItemID: &itemID,
	})
	require.Error(t, err)

	// Within caps, empty title + duration → defaulted from the catalog item.
	saved, err := svc.UpsertServicePackage(ctx, provider.ID, &models.ServicePackage{
		SubcategoryID: "sub", PriceMinor: 90000, Currency: "INR", CatalogItemID: &itemID,
	})
	require.NoError(t, err)
	assert.Equal(t, "Premium Spa", saved.Title)
	assert.EqualValues(t, 60, saved.DurationMinutes)

	// Unknown catalog item → rejected.
	bad := "does-not-exist"
	_, err = svc.UpsertServicePackage(ctx, provider.ID, &models.ServicePackage{
		SubcategoryID: "sub", Title: "x", PriceMinor: 90000, Currency: "INR", DurationMinutes: 60, CatalogItemID: &bad,
	})
	require.Error(t, err)

	// Resolver error (booking unreachable) → caps advisory, package still saves.
	svc.SetCatalogItemResolver(&fakeCatalogResolver{err: errors.New("booking down")})
	_, err = svc.UpsertServicePackage(ctx, provider.ID, &models.ServicePackage{
		SubcategoryID: "sub", Title: "Fallback", PriceMinor: 1, Currency: "INR", DurationMinutes: 30, CatalogItemID: &itemID,
	})
	require.NoError(t, err)
}
