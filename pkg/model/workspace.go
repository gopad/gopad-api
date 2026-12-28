package model

import (
	"context"
	"time"

	"github.com/uptrace/bun"
)

var (
	_ bun.BeforeAppendModelHook = (*Workspace)(nil)
)

// Workspace defines the model for workspaces table, the container that holds
// documents and members and the main sharing boundary.
type Workspace struct {
	bun.BaseModel `bun:"table:workspaces"`

	ID        string      `bun:",pk,type:varchar(26)"`
	Slug      string      `bun:",unique,type:varchar(255)"`
	Name      string      `bun:"type:varchar(255)"`
	CreatedAt time.Time   `bun:",nullzero,notnull,default:current_timestamp"`
	UpdatedAt time.Time   `bun:",nullzero,notnull,default:current_timestamp"`
	Documents []*Document `bun:"rel:has-many,join:id=workspace_id"`
}

// BeforeAppendModel implements the bun hook interface.
func (m *Workspace) BeforeAppendModel(_ context.Context, query bun.Query) error {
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
