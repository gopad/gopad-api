package migrations

import (
	"context"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type AccessToken struct {
			bun.BaseModel `bun:"table:access_tokens"`

			ID     string `bun:",pk,type:varchar(20)"`
			UserID string `bun:"type:varchar(20)"`
		}

		_, err := db.NewCreateIndex().
			Model((*AccessToken)(nil)).
			Index("access_tokens_user_id_idx").
			Column("user_id").
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		type AccessToken struct {
			bun.BaseModel `bun:"table:access_tokens"`
		}

		_, err := db.NewDropIndex().
			Model((*AccessToken)(nil)).
			IfExists().
			Index("access_tokens_user_id_idx").
			Exec(ctx)

		return err
	})
}
