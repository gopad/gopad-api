package model

import (
	"context"
	"strings"
	"time"

	"github.com/dchest/uniuri"
	"github.com/uptrace/bun"
)

var (
	_ bun.BeforeAppendModelHook = (*AccessToken)(nil)
)

const (
	// AccessTokenKindPersonal is the kind of a token of a person.
	AccessTokenKindPersonal = "personal"

	// AccessTokenKindService is the kind of a token of a service account.
	AccessTokenKindService = "service"

	// AccessTokenScopeRead lets a token read and nothing else.
	AccessTokenScopeRead = "read"

	// AccessTokenScopeWrite lets a token do what its owner may do.
	AccessTokenScopeWrite = "write"
)

// AccessToken defines the model for access_tokens table. Only the hash of the
// token is stored, never the token.
type AccessToken struct {
	bun.BaseModel `bun:"table:access_tokens"`

	ID         string    `bun:",pk,type:varchar(20)"`
	UserID     string    `bun:"type:varchar(20),notnull"`
	User       *User     `bun:"rel:belongs-to,join:user_id=id"`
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

// BeforeAppendModel implements the bun hook interface.
func (m *AccessToken) BeforeAppendModel(_ context.Context, query bun.Query) error {
	switch query.(type) {
	case *bun.InsertQuery:
		if m.ID == "" {
			m.ID = strings.ToLower(uniuri.NewLen(uniuri.UUIDLen))
		}

		m.CreatedAt = time.Now().UTC()
		m.UpdatedAt = time.Now().UTC()
	case *bun.UpdateQuery:
		m.UpdatedAt = time.Now().UTC()
	}

	return nil
}

// Expired reports whether the token is past its expiry at the given time.
func (m *AccessToken) Expired(now time.Time) bool {
	return !m.ExpiresAt.IsZero() && !now.Before(m.ExpiresAt)
}

// Revoked reports whether the token was revoked.
func (m *AccessToken) Revoked() bool {
	return !m.RevokedAt.IsZero()
}
