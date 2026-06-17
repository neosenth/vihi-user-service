package service

import (
	"context"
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

func TestBecomeProvider_WithCategoriesAndAreaGoesLive(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro2")

	profile, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{
		CategoryIDs: []string{"cat-1", "cat-2"},
		ServiceArea: &ServiceAreaInput{City: "Pune", CenterLat: 18.5, CenterLng: 73.8, RadiusKm: 20},
		Headline:    "Best decorations",
	})
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusLive, profile.Status)
	assert.Equal(t, []string{"cat-1", "cat-2"}, profile.CategoryIDs)
	require.NotNil(t, profile.ServiceAreaCity)
	assert.Equal(t, "Pune", *profile.ServiceAreaCity)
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

func TestUpsertProviderProfile_PromotesToLive(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro5")

	_, err := svc.BecomeProvider(ctx, user.ID, ProviderProfileInput{})
	require.NoError(t, err)

	updated, err := svc.UpsertProviderProfile(ctx, user.ID, ProviderProfileInput{
		CategoryIDs: []string{"cat-9"},
		ServiceArea: &ServiceAreaInput{City: "Mumbai", RadiusKm: 10},
		Headline:    "Live now",
		BioLong:     "long bio",
	})
	require.NoError(t, err)
	assert.Equal(t, models.ProviderStatusLive, updated.Status)
	assert.Equal(t, "Live now", updated.Headline)
	assert.Equal(t, "long bio", updated.BioLong)
}

func TestServicePackage_UpsertAndList(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := seedUser(t, svc, "pro6")

	pkg := &models.ServicePackage{
		CategoryID: "cat-1",
		Title:      "Birthday Decor",
		PriceMinor: 500000,
		Currency:   "INR",
		Duration:   "3h",
		Active:     true,
	}
	saved, err := svc.UpsertServicePackage(ctx, user.ID, pkg)
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, saved.ID)
	assert.Equal(t, user.ID, saved.ProviderID)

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

	saved, err := svc.UpsertServicePackage(ctx, owner.ID, &models.ServicePackage{Title: "p"})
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
	_, err = svc.UpsertServicePackage(ctx, user.ID, &models.ServicePackage{Title: "p"})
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
