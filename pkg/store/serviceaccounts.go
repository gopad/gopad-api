package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/gopad/gopad-api/pkg/model"
)

// ServiceAccounts provides all database operations related to service
// accounts: users of the kind service, without a password, that act through
// access tokens only.
type ServiceAccounts struct {
	client *Store
}

var serviceAccountSorts = map[string]string{
	"username":   "username",
	"fullname":   "fullname",
	"active":     "active",
	"created_at": "created_at",
	"updated_at": "updated_at",
}

// List returns the service accounts.
func (s *ServiceAccounts) List(ctx context.Context, params model.ListParams) ([]*model.User, int64, error) {
	records := make([]*model.User, 0)

	q := s.client.handle.NewSelect().
		Model(&records).
		Where("kind = ?", model.UserKindService)

	if val, ok := serviceAccountSorts[params.Sort]; ok {
		q = q.Order(val + " " + sortOrder(params.Order))
	} else {
		q = q.Order("username ASC")
	}

	if params.Search != "" {
		q = s.client.SearchQuery(q, params.Search)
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

// Show returns a service account by id or username.
func (s *ServiceAccounts) Show(ctx context.Context, name string) (*model.User, error) {
	record := &model.User{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Where("kind = ?", model.UserKindService).
		Where("id = ? OR username = ?", name, name).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return record, ErrServiceAccountNotFound
		}

		return record, err
	}

	return record, nil
}

// Create stores a new service account, active and without any credential.
func (s *ServiceAccounts) Create(ctx context.Context, record *model.User) error {
	record.Kind = model.UserKindService
	record.Active = true
	record.Admin = false
	record.Password = ""
	record.Hashword = ""
	record.Username = strings.TrimSpace(record.Username)

	return s.client.Users.Create(ctx, record)
}

// Update stores the changes of a service account. A deactivated account loses
// every token at once, because tokens are only valid for an active owner, and
// the tokens are revoked as well so that a later activation does not bring
// them back.
func (s *ServiceAccounts) Update(ctx context.Context, record *model.User) error {
	record.Kind = model.UserKindService
	record.Admin = false
	record.Password = ""

	if err := s.client.Users.Update(ctx, record); err != nil {
		return err
	}

	if !record.Active {
		return s.client.Tokens.RevokeAll(ctx, record.ID)
	}

	return nil
}

// Delete removes a service account and its tokens.
func (s *ServiceAccounts) Delete(ctx context.Context, name string) error {
	record, err := s.Show(ctx, name)

	if err != nil {
		return err
	}

	if _, err := s.client.handle.NewDelete().
		Model((*model.AccessToken)(nil)).
		Where("user_id = ?", record.ID).
		Exec(ctx); err != nil {
		return err
	}

	_, err = s.client.handle.NewDelete().
		Model((*model.User)(nil)).
		Where("id = ?", record.ID).
		Exec(ctx)

	return err
}
