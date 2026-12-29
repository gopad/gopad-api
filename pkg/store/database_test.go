//go:build database

package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/stretchr/testify/require"
)

// TestTokensOnTheConfiguredDatabase runs the migrations and the access token
// flow on the database the GOPAD_API_DATABASE_* settings name (a PostgreSQL or
// MariaDB container of `mise run test:container up`), and is skipped without
// them.
// configuredStore opens the migrated database of the GOPAD_API_DATABASE_*
// settings, the test is skipped without them.
func configuredStore(t *testing.T, checker authz.Checker) *Store {
	t.Helper()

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
		checker,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = storage.Close() })

	_, err = storage.Migrate(context.Background())
	require.NoError(t, err)

	return storage
}

// TestTokensOnTheConfiguredDatabase runs the migrations and the access token
// flow on the database the GOPAD_API_DATABASE_* settings name (a PostgreSQL or
// MariaDB container of `mise run test:container up`), and is skipped without
// them.
func TestTokensOnTheConfiguredDatabase(t *testing.T) {
	storage := configuredStore(t, nil)
	ctx := context.Background()

	suffix := strings.ToLower(time.Now().Format("150405"))

	owner := &model.User{Username: "tok-" + suffix, Email: "tok@example.com", Password: "secret", Active: true}
	require.NoError(t, storage.Users.Create(ctx, owner))
	require.Equal(t, model.UserKindUser, owner.Kind)

	account, err := storage.Users.CreateServiceAccount(ctx, "svc-"+suffix, "")
	require.NoError(t, err)

	for _, who := range []*model.User{owner, account} {
		record, secret, err := storage.Tokens.Create(ctx, who, "x", "", time.Now().Add(time.Hour))
		require.NoError(t, err)

		got, user, err := storage.Tokens.Authenticate(ctx, secret)
		require.NoError(t, err)
		require.Equal(t, record.ID, got.ID)
		require.Equal(t, who.ID, user.ID)

		require.NoError(t, storage.Tokens.Revoke(ctx, who, record.ID))

		_, _, err = storage.Tokens.Authenticate(ctx, secret)
		require.ErrorIs(t, err, ErrTokenInvalid)
	}

	require.NoError(t, storage.Users.DeleteServiceAccount(ctx, account.ID))
	require.NoError(t, storage.Users.Delete(ctx, owner.ID))
}

// TestWorkspacesOnTheConfiguredDatabase runs the workspace and document flow,
// with the unique slugs, the scoping and the tuples, on the configured
// database.
func TestWorkspacesOnTheConfiguredDatabase(t *testing.T) {
	checker, err := authz.New(config.Authz{
		Driver:  "sqlite3",
		Name:    filepath.Join(t.TempDir(), "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = checker.Close() })

	storage := configuredStore(t, checker)
	ctx := context.Background()
	suffix := strings.ToLower(time.Now().Format("150405"))

	owner := &model.User{Username: "ws-" + suffix, Email: "ws@example.com", Password: "secret", Active: true}
	require.NoError(t, storage.Users.Create(ctx, owner))

	view := storage.WithPrincipal(owner)

	workspace := &model.Workspace{Name: "Notes " + suffix}
	require.NoError(t, view.Workspaces.Create(ctx, workspace))

	twin := &model.Workspace{Name: "Notes " + suffix}
	require.NoError(t, view.Workspaces.Create(ctx, twin))
	require.NotEqual(t, workspace.Slug, twin.Slug)

	document := &model.Document{Title: "Ideas", Content: strings.Repeat("markdown ", 2000)}
	require.NoError(t, view.Documents.Create(ctx, workspace, document))

	same := &model.Document{Title: "Ideas", Slug: document.Slug}
	require.Error(t, view.Documents.Create(ctx, workspace, same))
	require.NoError(t, view.Documents.Create(ctx, twin, &model.Document{Title: "Ideas"}))

	found, err := view.Documents.Show(ctx, workspace, document.Slug)
	require.NoError(t, err)
	require.Equal(t, document.Content, found.Content)

	_, err = view.Documents.Show(ctx, twin, document.ID)
	require.ErrorIs(t, err, ErrDocumentNotFound)

	records, total, err := view.Workspaces.List(ctx, model.ListParams{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	require.Len(t, records, 2)

	require.NoError(t, view.Workspaces.Delete(ctx, workspace.ID))
	require.NoError(t, view.Workspaces.Delete(ctx, twin.ID))
	require.NoError(t, storage.Users.Delete(ctx, owner.ID))
}
