package migrations

import (
	"context"
	"time"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type Document struct {
			bun.BaseModel `bun:"table:documents"`

			ID          string    `bun:",pk,type:varchar(26)"`
			WorkspaceID string    `bun:"type:varchar(26),notnull"`
			Slug        string    `bun:"type:varchar(255)"`
			Title       string    `bun:"type:varchar(255)"`
			Content     string    `bun:"type:text"`
			CreatedAt   time.Time `bun:",nullzero,notnull,default:current_timestamp"`
			UpdatedAt   time.Time `bun:",nullzero,notnull,default:current_timestamp"`
		}

		_, err := db.NewCreateTable().
			Model((*Document)(nil)).
			WithForeignKeys().
			ForeignKey(`(workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE`).
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		type Document struct {
			bun.BaseModel `bun:"table:documents"`
		}

		_, err := db.NewDropTable().
			Model((*Document)(nil)).
			IfExists().
			Exec(ctx)

		return err
	})
}
