package store

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/stretchr/testify/require"
)

// TestTokensOnTheConfiguredDatabase runs the migrations and the access token
// flow on the database the GOPAD_API_DATABASE_* settings name (a PostgreSQL or
// MariaDB container of `mise run test:container up`), and is skipped without
// them.
func TestTokensOnTheConfiguredDatabase(t *testing.T) {
	driver := os.Getenv("GOPAD_API_DATABASE_DRIVER")

	if driver == "" || driver == "sqlite3" {
		t.Skip("no external database configured")
	}

	options := map[string]string{}

	for _, pair := range strings.Split(os.Getenv("GOPAD_API_DATABASE_OPTIONS"), ",") {
		if key, value, ok := strings.Cut(pair, "="); ok {
			options[key] = value
		}
	}

	storage, err := NewStore(
		config.Database{
			Driver:   driver,
			Address:  os.Getenv("GOPAD_API_DATABASE_ADDRESS"),
			Port:     os.Getenv("GOPAD_API_DATABASE_PORT"),
			Username: os.Getenv("GOPAD_API_DATABASE_USERNAME"),
			Password: os.Getenv("GOPAD_API_DATABASE_PASSWORD"),
			Name:     os.Getenv("GOPAD_API_DATABASE_NAME"),
			Options:  options,
		},
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		nil,
		nil,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = storage.Close() })

	ctx := context.Background()

	_, err = storage.Migrate(ctx)
	require.NoError(t, err)

	suffix := strings.ToLower(time.Now().Format("150405"))

	owner := &model.User{Username: "tok-" + suffix, Email: "tok@example.com", Password: "secret", Active: true}
	require.NoError(t, storage.Users.Create(ctx, owner))
	require.Equal(t, model.UserKindUser, owner.Kind)

	account := &model.User{Username: "svc-" + suffix}
	require.NoError(t, storage.ServiceAccounts.Create(ctx, account))

	for _, who := range []*model.User{owner, account} {
		record, secret, err := storage.Tokens.Create(ctx, CreateToken{Owner: who, Name: "x", MaxLifetime: time.Hour})
		require.NoError(t, err)

		got, user, err := storage.Tokens.Authenticate(ctx, secret)
		require.NoError(t, err)
		require.Equal(t, record.ID, got.ID)
		require.Equal(t, who.ID, user.ID)

		require.NoError(t, storage.Tokens.Revoke(ctx, who.ID, record.ID))

		_, _, err = storage.Tokens.Authenticate(ctx, secret)
		require.ErrorIs(t, err, ErrInvalidAccessToken)
	}

	require.NoError(t, storage.ServiceAccounts.Delete(ctx, account.ID))
	require.NoError(t, storage.Users.Delete(ctx, owner.ID))
}
