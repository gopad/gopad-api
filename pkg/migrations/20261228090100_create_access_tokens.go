package migrations

import (
	"context"
	"time"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type AccessToken struct {
			bun.BaseModel `bun:"table:access_tokens"`

			ID         string    `bun:",pk,type:varchar(20)"`
			UserID     string    `bun:"type:varchar(20),notnull"`
			CreatedBy  string    `bun:"type:varchar(20)"`
			Name       string    `bun:"type:varchar(255)"`
			Kind       string    `bun:"type:varchar(20)"`
			Scope      string    `bun:"type:varchar(20)"`
			Prefix     string    `bun:"type:varchar(32)"`
			Hash       string    `bun:",unique,type:varchar(64)"`
			ExpiresAt  time.Time `bun:",nullzero"`
			LastUsedAt time.Time `bun:",nullzero"`
			RevokedAt  time.Time `bun:",nullzero"`
			CreatedAt  time.Time `bun:",nullzero,notnull,default:current_timestamp"`
			UpdatedAt  time.Time `bun:",nullzero,notnull,default:current_timestamp"`
		}

		_, err := db.NewCreateTable().
			Model((*AccessToken)(nil)).
			WithForeignKeys().
			ForeignKey(`(user_id) REFERENCES users (id) ON DELETE CASCADE`).
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		type AccessToken struct {
			bun.BaseModel `bun:"table:access_tokens"`
		}

		_, err := db.NewDropTable().
			Model((*AccessToken)(nil)).
			IfExists().
			Exec(ctx)

		return err
	})
}
