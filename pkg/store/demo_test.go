package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/stretchr/testify/require"
)

func newDemoStore(t *testing.T) *Store {
	t.Helper()

	dir := t.TempDir()

	checker, err := authz.New(config.Authz{
		Driver:  "sqlite3",
		Name:    filepath.Join(dir, "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = checker.Close() })

	storage, err := NewStore(
		config.Database{
			Driver:  "sqlite3",
			Name:    filepath.Join(dir, "gopad.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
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

func TestDemo(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)

	require.NoError(t, storage.Admin("admin", "secret", "admin@localhost", config.PasswordPolicyInitial))

	admin, err := storage.Users.Show(ctx, "admin")
	require.NoError(t, err)

	require.NoError(t, storage.Demo(ctx, admin))
	require.ErrorIs(t, storage.Demo(ctx, admin), ErrDemoExists)

	storage = storage.WithPrincipal(admin)

	users, _, err := storage.Users.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.Len(t, users, 1+len(demoUsers))

	groups, _, err := storage.Groups.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.Len(t, groups, len(demoGroups))

	members, _, err := storage.Groups.ListUsers(ctx, model.UserGroupParams{GroupID: groups[0].ID})
	require.NoError(t, err)
	require.NotEmpty(t, members)
}
