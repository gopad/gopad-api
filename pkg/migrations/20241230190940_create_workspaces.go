package migrations

import (
	"context"
	"time"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type Workspace struct {
			bun.BaseModel `bun:"table:workspaces"`

			ID        string    `bun:",pk,type:varchar(26)"`
			Slug      string    `bun:",unique,type:varchar(255)"`
			Name      string    `bun:"type:varchar(255)"`
			CreatedAt time.Time `bun:",nullzero,notnull,default:current_timestamp"`
			UpdatedAt time.Time `bun:",nullzero,notnull,default:current_timestamp"`
		}

		_, err := db.NewCreateTable().
			Model((*Workspace)(nil)).
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		type Workspace struct {
			bun.BaseModel `bun:"table:workspaces"`
		}

		_, err := db.NewDropTable().
			Model((*Workspace)(nil)).
			IfExists().
			Exec(ctx)

		return err
	})
}
