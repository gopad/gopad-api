package command

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/config"
)

const (
	// migrationWait is how long a server that does not migrate by itself
	// waits for the migration job.
	migrationWait = 2 * time.Minute

	// migrationInterval is the first pause between two checks.
	migrationInterval = 500 * time.Millisecond
)

// waitForMigrations blocks until pending reports nothing left to apply and
// fails with a hint to the migrate command when the time is over. It never
// changes the schema.
func waitForMigrations(
	ctx context.Context,
	pending func(context.Context) (int, error),
	timeout time.Duration,
	interval time.Duration,
) error {
	policy := backoff.NewExponentialBackOff()
	policy.InitialInterval = interval

	_, err := backoff.Retry(
		ctx,
		func() (bool, error) {
			count, err := pending(ctx)

			if err != nil {
				return false, err
			}

			if count > 0 {
				return false, fmt.Errorf("%d migrations are pending", count)
			}

			return true, nil
		},
		backoff.WithBackOff(policy),
		backoff.WithMaxElapsedTime(timeout),
		backoff.WithNotify(func(err error, dur time.Duration) {
			slog.Info(
				"Waiting for database migrations",
				slog.Any("reason", err),
				slog.Duration("retry", dur),
			)
		}),
	)

	if err != nil {
		return errors.Join(
			errors.New("run the migrations with `gopad-api database migrate`"),
			err,
		)
	}

	return nil
}

// newChecker builds the authorization checker of the server. With
// database.migrate off the embedded datastore is not migrated either, the
// bootstrap fails until the migration job has created its schema, so it waits
// for it like the database does.
func newChecker(ctx context.Context, c *config.Config) (authz.Checker, error) {
	if c.Database.Migrate || c.Authz.IsExternal() {
		return authz.New(c.Authz)
	}

	var checker authz.Checker

	_, err := backoff.Retry(
		ctx,
		func() (bool, error) {
			var err error

			checker, err = authz.New(c.Authz, authz.WithoutDatastoreMigration())

			return err == nil, err
		},
		backoff.WithBackOff(backoff.NewExponentialBackOff()),
		backoff.WithMaxElapsedTime(migrationWait),
		backoff.WithNotify(func(err error, dur time.Duration) {
			slog.Info(
				"Waiting for database migrations",
				slog.String("target", "authz"),
				slog.Any("reason", err),
				slog.Duration("retry", dur),
			)
		}),
	)

	if err != nil {
		return nil, errors.Join(
			errors.New("run the migrations with `gopad-api database migrate`"),
			err,
		)
	}

	return checker, nil
}
