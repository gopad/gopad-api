package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/token"
	"github.com/gopad/gopad-api/pkg/validate"
)

// touchEvery is how often the last use of a token is written at most, the
// time of the use is only as exact as that.
const touchEvery = time.Minute

// touches remembers when the last use of a token was written, so that a busy
// script does not cause a write per request. The cache is shared by all views
// of a store.
type touches struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// due reports whether the use of the token has to be written now.
func (t *touches) due(id string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.seen == nil {
		t.seen = map[string]time.Time{}
	}

	if last, ok := t.seen[id]; ok && now.Sub(last) < touchEvery {
		return false
	}

	if len(t.seen) > 10000 {
		t.seen = map[string]time.Time{}
	}

	t.seen[id] = now

	return true
}

// Tokens provides all database operations related to access tokens.
type Tokens struct {
	client *Store
}

// CreateToken describes an access token that is asked for.
type CreateToken struct {
	// Owner is the user the token acts as, a person or a service account.
	Owner *model.User

	// CreatedBy is the id of the user that creates the token.
	CreatedBy string

	// Name is the label of the token.
	Name string

	// Scope is read or write, write when empty.
	Scope string

	// ExpiresAt is when the token ends, MaxLifetime from now when zero.
	ExpiresAt time.Time

	// MaxLifetime is the longest lifetime of a token.
	MaxLifetime time.Duration
}

// ListSorts are the columns a list of tokens can be sorted by.
var tokenSorts = map[string]string{
	"name":         "name",
	"created_at":   "created_at",
	"expires_at":   "expires_at",
	"last_used_at": "last_used_at",
}

// Create stores a new access token and returns it together with the secret,
// which exists only in this answer.
func (s *Tokens) Create(ctx context.Context, params CreateToken) (*model.AccessToken, string, error) {
	now := time.Now().UTC()

	if params.Scope == "" {
		params.Scope = model.AccessTokenScopeWrite
	}

	errs := validate.Errors{}

	if err := validation.Validate(
		strings.TrimSpace(params.Name),
		validation.Required,
		validation.Length(1, 255),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "name", Error: err})
	}

	if err := validation.Validate(
		params.Scope,
		validation.In(model.AccessTokenScopeRead, model.AccessTokenScopeWrite),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "scope", Error: fmt.Errorf("must be read or write")})
	}

	if params.ExpiresAt.IsZero() {
		params.ExpiresAt = now.Add(params.MaxLifetime)
	} else {
		params.ExpiresAt = params.ExpiresAt.UTC()

		if !params.ExpiresAt.After(now) {
			errs.Errors = append(errs.Errors, validate.Error{Field: "expires_at", Error: fmt.Errorf("must be in the future")})
		} else if params.MaxLifetime > 0 && params.ExpiresAt.After(now.Add(params.MaxLifetime)) {
			errs.Errors = append(errs.Errors, validate.Error{Field: "expires_at", Error: fmt.Errorf("must not be later than %s from now", params.MaxLifetime)})
		}
	}

	if len(errs.Errors) > 0 {
		return nil, "", errs
	}

	kind, tokenKind := model.AccessTokenKindPersonal, token.KindPersonal

	if params.Owner.Kind == model.UserKindService {
		kind, tokenKind = model.AccessTokenKindService, token.KindService
	}

	generated, err := token.NewAccess(tokenKind)

	if err != nil {
		return nil, "", fmt.Errorf("failed to generate access token: %w", err)
	}

	record := &model.AccessToken{
		UserID:    params.Owner.ID,
		CreatedBy: params.CreatedBy,
		Name:      strings.TrimSpace(params.Name),
		Kind:      kind,
		Scope:     params.Scope,
		Prefix:    generated.Prefix,
		Hash:      generated.Hash,
		ExpiresAt: params.ExpiresAt,
	}

	if _, err := s.client.handle.NewInsert().
		Model(record).
		Exec(ctx); err != nil {
		return nil, "", err
	}

	return record, generated.Secret, nil
}

// List returns the tokens of an owner that are not revoked.
func (s *Tokens) List(ctx context.Context, ownerID string, params model.ListParams) ([]*model.AccessToken, int64, error) {
	records := make([]*model.AccessToken, 0)

	q := s.client.handle.NewSelect().
		Model(&records).
		Where("user_id = ?", ownerID).
		Where("revoked_at IS NULL")

	if val, ok := tokenSorts[params.Sort]; ok {
		q = q.Order(val + " " + sortOrder(params.Order))
	} else {
		q = q.Order("created_at DESC")
	}

	counter, err := q.Count(ctx)

	if err != nil {
		return nil, 0, err
	}

	if params.Limit > 0 {
		q = q.Limit(params.Limit)
	}

	if params.Offset > 0 {
		q = q.Offset(params.Offset)
	}

	if err := q.Scan(ctx); err != nil {
		return nil, int64(counter), err
	}

	return records, int64(counter), nil
}

// Revoke ends a token of an owner immediately. A token of someone else, an
// unknown one and one that is revoked already are all not found.
func (s *Tokens) Revoke(ctx context.Context, ownerID, id string) error {
	now := time.Now().UTC()

	res, err := s.client.handle.NewUpdate().
		Model((*model.AccessToken)(nil)).
		Set("revoked_at = ?", now).
		Set("updated_at = ?", now).
		Where("id = ?", id).
		Where("user_id = ?", ownerID).
		Where("revoked_at IS NULL").
		Exec(ctx)

	if err != nil {
		return err
	}

	if count, err := res.RowsAffected(); err == nil && count == 0 {
		return ErrTokenNotFound
	}

	return nil
}

// RevokeAll ends every token of an owner, for a deactivated or deleted owner.
func (s *Tokens) RevokeAll(ctx context.Context, ownerID string) error {
	now := time.Now().UTC()

	_, err := s.client.handle.NewUpdate().
		Model((*model.AccessToken)(nil)).
		Set("revoked_at = ?", now).
		Set("updated_at = ?", now).
		Where("user_id = ?", ownerID).
		Where("revoked_at IS NULL").
		Exec(ctx)

	return err
}

// Authenticate resolves an access token to the token and the user that owns
// it. The owner is read at every call, so a user that was deactivated or
// removed loses all tokens at once. Whatever is wrong with the token, the
// error is the same.
func (s *Tokens) Authenticate(ctx context.Context, raw string) (*model.AccessToken, *model.User, error) {
	kind, err := token.ParseAccess(raw)

	if err != nil {
		return nil, nil, ErrInvalidAccessToken
	}

	hash := token.HashAccess(raw)
	record := &model.AccessToken{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Relation("User").
		Where("access_token.hash = ?", hash).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrInvalidAccessToken
		}

		return nil, nil, err
	}

	now := time.Now().UTC()

	if !token.EqualHash(record.Hash, hash) ||
		record.Revoked() ||
		record.Expired(now) ||
		record.User == nil ||
		!record.User.Active {
		return nil, nil, ErrInvalidAccessToken
	}

	// A personal token belongs to a person and a service token to a service
	// account, nothing else.
	if (kind == token.KindPersonal && record.User.Kind != model.UserKindUser) ||
		(kind == token.KindService && record.User.Kind != model.UserKindService) {
		return nil, nil, ErrInvalidAccessToken
	}

	owner, err := s.client.Auth.ByID(ctx, record.UserID)

	if err != nil {
		return nil, nil, ErrInvalidAccessToken
	}

	if s.client.touches.due(record.ID, now) {
		// The time of the last use is a hint for the owner, a failed write
		// must not fail the request.
		_, _ = s.client.handle.NewUpdate().
			Model((*model.AccessToken)(nil)).
			Set("last_used_at = ?", now).
			Where("id = ?", record.ID).
			Exec(ctx)

		record.LastUsedAt = now
	}

	record.User = nil

	return record, owner, nil
}

// tokenGrace is how long an expired or revoked token stays in the table, so
// that the last use and the owner can still be looked up.
const tokenGrace = 30 * 24 * time.Hour

// Cleanup removes the tokens that expired or were revoked longer than the
// grace period ago.
func (s *Tokens) Cleanup(ctx context.Context) error {
	limit := time.Now().UTC().Add(-tokenGrace)

	_, err := s.client.handle.NewDelete().
		Model((*model.AccessToken)(nil)).
		Where("expires_at < ? OR revoked_at < ?", limit, limit).
		Exec(ctx)

	return err
}
