package command

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWaitForMigrationsReturnsWhenNothingIsPending(t *testing.T) {
	calls := 0

	err := waitForMigrations(context.Background(), func(context.Context) (int, error) {
		calls++

		if calls < 3 {
			return 2, nil
		}

		return 0, nil
	}, 5*time.Second, time.Millisecond)

	require.NoError(t, err)
	assert.Equal(t, 3, calls)
}

func TestWaitForMigrationsNamesTheCommandWhenTheTimeIsOver(t *testing.T) {
	err := waitForMigrations(context.Background(), func(context.Context) (int, error) {
		return 4, nil
	}, 50*time.Millisecond, time.Millisecond)

	require.Error(t, err)
	assert.ErrorContains(t, err, "`gopad-api database migrate`")
	assert.ErrorContains(t, err, "4 migrations are pending")

	err = waitForMigrations(context.Background(), func(context.Context) (int, error) {
		return 0, errors.New("no migration table")
	}, 50*time.Millisecond, time.Millisecond)

	assert.ErrorContains(t, err, "no migration table")
}

func openStore(t *testing.T, dir string) *store.Store {
	t.Helper()

	storage, err := store.NewStore(
		config.Database{
			Driver:  "sqlite3",
			Name:    filepath.Join(dir, "gopad.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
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

	return storage
}

// A database that was never migrated is not touched by the check, one that
// was migrated has nothing pending.
func TestPendingNeverWritesTheSchema(t *testing.T) {
	ctx := context.Background()
	storage := openStore(t, t.TempDir())

	_, err := storage.Pending(ctx)
	require.Error(t, err, "no migration table yet")

	// Still no table: the check did not create it.
	_, err = storage.Pending(ctx)
	require.Error(t, err)

	err = waitForMigrations(ctx, storage.Pending, 50*time.Millisecond, time.Millisecond)
	require.ErrorContains(t, err, "`gopad-api database migrate`")

	_, err = storage.Migrate(ctx)
	require.NoError(t, err)

	count, err := storage.Pending(ctx)
	require.NoError(t, err)
	assert.Zero(t, count)

	require.NoError(t, waitForMigrations(ctx, storage.Pending, time.Second, time.Millisecond))
}

// The embedded authorization datastore follows the same switch: it is only
// opened while the job has not prepared it, and works once it has.
func TestCheckerWithoutDatastoreMigration(t *testing.T) {
	backend := config.Authz{
		Mode:    config.AuthzModeEmbedded,
		Driver:  "sqlite3",
		Name:    filepath.Join(t.TempDir(), "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	}

	_, err := authz.New(backend, authz.WithoutDatastoreMigration())
	require.Error(t, err)

	prepared, err := authz.New(backend)
	require.NoError(t, err)
	require.NoError(t, prepared.Close())

	opened, err := authz.New(backend, authz.WithoutDatastoreMigration())
	require.NoError(t, err)
	require.NoError(t, opened.Close())
}
