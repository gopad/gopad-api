package model

import (
	"context"
	"time"

	"github.com/uptrace/bun"
)

var (
	_ bun.BeforeAppendModelHook = (*Document)(nil)
)

// Document defines the model for documents table, a markdown text that lives
// in exactly one workspace.
type Document struct {
	bun.BaseModel `bun:"table:documents"`

	ID          string     `bun:",pk,type:varchar(26)"`
	WorkspaceID string     `bun:"type:varchar(26),notnull"`
	Workspace   *Workspace `bun:"rel:belongs-to,join:workspace_id=id"`
	Slug        string     `bun:"type:varchar(255)"`
	Title       string     `bun:"type:varchar(255)"`
	Content     string     `bun:"type:text"`
	CreatedAt   time.Time  `bun:",nullzero,notnull,default:current_timestamp"`
	UpdatedAt   time.Time  `bun:",nullzero,notnull,default:current_timestamp"`
}

// BeforeAppendModel implements the bun hook interface.
func (m *Document) BeforeAppendModel(_ context.Context, query bun.Query) error {
	switch query.(type) {
	case *bun.InsertQuery:
		if m.ID == "" {
			m.ID = NewID()
		}

		m.CreatedAt = time.Now()
		m.UpdatedAt = time.Now()
	case *bun.UpdateQuery:
		m.UpdatedAt = time.Now()
	}

	return nil
}
