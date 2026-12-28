package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/token"
	"github.com/stretchr/testify/require"
)

func newTokenFixture(t *testing.T) (*Store, *model.User) {
	t.Helper()

	storage := newDemoStore(t)
	ctx := context.Background()

	owner := &model.User{Username: "alice", Email: "alice@example.com", Password: "secret", Active: true}
	require.NoError(t, storage.Users.Create(ctx, owner))

	return storage, owner
}

func TestTokenCreateAndAuthenticate(t *testing.T) {
	storage, owner := newTokenFixture(t)
	ctx := context.Background()

	record, secret, err := storage.Tokens.Create(ctx, CreateToken{
		Owner:       owner,
		CreatedBy:   owner.ID,
		Name:        "ci",
		MaxLifetime: 24 * time.Hour,
	})
	require.NoError(t, err)

	require.True(t, strings.HasPrefix(secret, "gpt_pat_"))
	require.Equal(t, model.AccessTokenKindPersonal, record.Kind)
	require.Equal(t, model.AccessTokenScopeWrite, record.Scope)
	require.False(t, record.ExpiresAt.IsZero())

	// Only the hash is stored.
	var stored model.AccessToken
	require.NoError(t, storage.handle.NewSelect().Model(&stored).Where("id = ?", record.ID).Scan(ctx))
	require.Equal(t, token.HashAccess(secret), stored.Hash)
	require.NotContains(t, stored.Prefix, secret)
	require.NotEqual(t, secret, stored.Hash)

	got, user, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, record.ID, got.ID)
	require.Equal(t, owner.ID, user.ID)

	// The use is written, but not on every request.
	require.NoError(t, storage.handle.NewSelect().Model(&stored).Where("id = ?", record.ID).Scan(ctx))
	require.False(t, stored.LastUsedAt.IsZero())

	first := stored.LastUsedAt

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.NoError(t, storage.handle.NewSelect().Model(&stored).Where("id = ?", record.ID).Scan(ctx))
	require.True(t, first.Equal(stored.LastUsedAt), "debounced")
}

func TestTokenAuthenticateRefuses(t *testing.T) {
	storage, owner := newTokenFixture(t)
	ctx := context.Background()

	_, secret, err := storage.Tokens.Create(ctx, CreateToken{Owner: owner, Name: "a", MaxLifetime: time.Hour})
	require.NoError(t, err)

	for name, raw := range map[string]string{
		"empty":   "",
		"garbage": "gpt_pat_nope",
		"jwt":     "abc.def.ghi",
	} {
		_, _, err := storage.Tokens.Authenticate(ctx, raw)
		require.ErrorIs(t, err, ErrInvalidAccessToken, name)
	}

	// Well formed but unknown.
	unknown, err := token.NewAccess(token.KindPersonal)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, unknown.Secret)
	require.ErrorIs(t, err, ErrInvalidAccessToken)

	// Expired.
	_, err = storage.handle.NewUpdate().
		Model((*model.AccessToken)(nil)).
		Set("expires_at = ?", time.Now().Add(-time.Minute).UTC()).
		Where("hash = ?", token.HashAccess(secret)).
		Exec(ctx)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrInvalidAccessToken)
}

func TestTokenRevoke(t *testing.T) {
	storage, owner := newTokenFixture(t)
	ctx := context.Background()

	other := &model.User{Username: "bob", Email: "bob@example.com", Password: "secret", Active: true}
	require.NoError(t, storage.Users.Create(ctx, other))

	record, secret, err := storage.Tokens.Create(ctx, CreateToken{Owner: owner, Name: "a", MaxLifetime: time.Hour})
	require.NoError(t, err)

	// Someone else cannot revoke it and cannot tell that it exists.
	require.ErrorIs(t, storage.Tokens.Revoke(ctx, other.ID, record.ID), ErrTokenNotFound)

	require.NoError(t, storage.Tokens.Revoke(ctx, owner.ID, record.ID))
	require.ErrorIs(t, storage.Tokens.Revoke(ctx, owner.ID, record.ID), ErrTokenNotFound)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrInvalidAccessToken)

	list, total, err := storage.Tokens.List(ctx, owner.ID, model.ListParams{})
	require.NoError(t, err)
	require.Empty(t, list)
	require.Zero(t, total)
}

func TestTokenInactiveOwner(t *testing.T) {
	storage, owner := newTokenFixture(t)
	ctx := context.Background()

	_, secret, err := storage.Tokens.Create(ctx, CreateToken{Owner: owner, Name: "a", MaxLifetime: time.Hour})
	require.NoError(t, err)

	owner.Active = false
	owner.Password = ""
	require.NoError(t, storage.Users.Update(ctx, owner))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrInvalidAccessToken)

	owner.Active = true
	require.NoError(t, storage.Users.Update(ctx, owner))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
}

func TestTokenValidation(t *testing.T) {
	storage, owner := newTokenFixture(t)
	ctx := context.Background()

	for name, params := range map[string]CreateToken{
		"no name":     {Owner: owner, MaxLifetime: time.Hour},
		"bad scope":   {Owner: owner, Name: "a", Scope: "admin", MaxLifetime: time.Hour},
		"in the past": {Owner: owner, Name: "a", ExpiresAt: time.Now().Add(-time.Hour), MaxLifetime: time.Hour},
		"too long":    {Owner: owner, Name: "a", ExpiresAt: time.Now().Add(48 * time.Hour), MaxLifetime: time.Hour},
		"only spaces": {Owner: owner, Name: "   ", MaxLifetime: time.Hour},
	} {
		_, _, err := storage.Tokens.Create(ctx, params)
		require.Error(t, err, name)
	}

	record, _, err := storage.Tokens.Create(ctx, CreateToken{
		Owner:       owner,
		Name:        "read only",
		Scope:       model.AccessTokenScopeRead,
		ExpiresAt:   time.Now().Add(30 * time.Minute),
		MaxLifetime: time.Hour,
	})
	require.NoError(t, err)
	require.Equal(t, model.AccessTokenScopeRead, record.Scope)
}

func TestServiceAccountTokens(t *testing.T) {
	storage, owner := newTokenFixture(t)
	ctx := context.Background()

	account := &model.User{Username: "deploy-bot", Fullname: "Deploy bot"}
	require.NoError(t, storage.ServiceAccounts.Create(ctx, account))
	require.Equal(t, model.UserKindService, account.Kind)
	require.True(t, account.Active)
	require.Empty(t, account.Hashword)

	// Not listed as a person.
	users, _, err := storage.Users.List(ctx, model.ListParams{})
	require.NoError(t, err)

	for _, user := range users {
		require.NotEqual(t, account.ID, user.ID)
	}

	accounts, total, err := storage.ServiceAccounts.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, account.ID, accounts[0].ID)

	_, err = storage.ServiceAccounts.Show(ctx, owner.ID)
	require.ErrorIs(t, err, ErrServiceAccountNotFound)

	record, secret, err := storage.Tokens.Create(ctx, CreateToken{Owner: account, CreatedBy: owner.ID, Name: "ci", MaxLifetime: time.Hour})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(secret, "gpt_sat_"))
	require.Equal(t, model.AccessTokenKindService, record.Kind)
	require.Equal(t, owner.ID, record.CreatedBy)

	_, user, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, account.ID, user.ID)

	// Deactivation revokes access at once, and a later activation does not
	// bring the token back.
	account.Active = false
	require.NoError(t, storage.ServiceAccounts.Update(ctx, account))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrInvalidAccessToken)

	account.Active = true
	require.NoError(t, storage.ServiceAccounts.Update(ctx, account))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrInvalidAccessToken)

	// Deleting removes the tokens.
	require.NoError(t, storage.ServiceAccounts.Delete(ctx, account.ID))
	require.ErrorIs(t, storage.ServiceAccounts.Delete(ctx, account.ID), ErrServiceAccountNotFound)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrInvalidAccessToken)
}

func TestTokenKindMustMatchOwner(t *testing.T) {
	storage, owner := newTokenFixture(t)
	ctx := context.Background()

	// A service token whose owner is a person is refused.
	forged, err := token.NewAccess(token.KindService)
	require.NoError(t, err)

	record := &model.AccessToken{
		UserID:    owner.ID,
		Name:      "forged",
		Kind:      model.AccessTokenKindService,
		Scope:     model.AccessTokenScopeWrite,
		Prefix:    forged.Prefix,
		Hash:      forged.Hash,
		ExpiresAt: time.Now().Add(time.Hour).UTC(),
	}
	_, err = storage.handle.NewInsert().Model(record).Exec(ctx)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, forged.Secret)
	require.ErrorIs(t, err, ErrInvalidAccessToken)
}

func TestTokensCleanupKeepsRecentOnes(t *testing.T) {
	storage, owner := newTokenFixture(t)
	ctx := context.Background()

	keep, _, err := storage.Tokens.Create(ctx, CreateToken{Owner: owner, Name: "keep", MaxLifetime: time.Hour})
	require.NoError(t, err)

	old, _, err := storage.Tokens.Create(ctx, CreateToken{Owner: owner, Name: "old", MaxLifetime: time.Hour})
	require.NoError(t, err)

	_, err = storage.handle.NewUpdate().
		Model((*model.AccessToken)(nil)).
		Set("expires_at = ?", time.Now().Add(-60*24*time.Hour)).
		Where("id = ?", old.ID).
		Exec(ctx)
	require.NoError(t, err)

	require.NoError(t, storage.Tokens.Cleanup(ctx))

	count, err := storage.handle.NewSelect().Model((*model.AccessToken)(nil)).Where("id = ?", keep.ID).Count(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)

	count, err = storage.handle.NewSelect().Model((*model.AccessToken)(nil)).Where("id = ?", old.ID).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}
