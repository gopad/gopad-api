package migrations

import (
	"context"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type Document struct {
			bun.BaseModel `bun:"table:documents"`

			WorkspaceID string `bun:"type:varchar(26)"`
			Slug        string `bun:"type:varchar(255)"`
		}

		_, err := db.NewCreateIndex().
			Model((*Document)(nil)).
			Index("documents_workspace_id_slug_idx").
			Unique().
			Column("workspace_id", "slug").
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		return dropIndex(ctx, db, "documents", "documents_workspace_id_slug_idx")
	})
}
