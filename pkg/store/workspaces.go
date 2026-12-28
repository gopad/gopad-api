package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/validate"
	"github.com/uptrace/bun"
)

// Workspaces provides all database operations related to workspaces.
type Workspaces struct {
	client *Store
}

// AllowedIDs returns the ids of the workspaces the principal may read, at any
// tier and whether granted directly or through a group, which the checker
// resolves in one question. A backend that cannot answer is undecidable.
func (s *Workspaces) AllowedIDs(ctx context.Context) ([]string, error) {
	result := []string{}

	if s.client.principal == nil {
		return result, nil
	}

	objects, err := s.client.authz.ListObjects(ctx, authzUserSubject(s.client.principal.ID), model.UserPerm, "workspace")

	if err != nil {
		return nil, undecidable(err)
	}

	for _, object := range objects {
		result = append(result, parseID(object))
	}

	return result, nil
}

// List implements the listing of all workspaces the principal may read.
func (s *Workspaces) List(ctx context.Context, params model.ListParams) ([]*model.Workspace, int64, error) {
	records := make([]*model.Workspace, 0)

	q := s.client.handle.NewSelect().
		Model(&records)

	if s.client.principal == nil || !s.client.principal.Admin {
		allowed, err := s.AllowedIDs(ctx)

		if err != nil {
			return nil, 0, err
		}

		if len(allowed) == 0 {
			return records, 0, nil
		}

		q = q.Where("workspace.id IN (?)", bun.List(allowed))
	}

	if val, ok := s.ValidSort(params.Sort); ok {
		q = q.Order(strings.Join([]string{val, sortOrder(params.Order)}, " "))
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

// Show implements the details for a specific workspace, named by id or slug.
func (s *Workspaces) Show(ctx context.Context, name string) (*model.Workspace, error) {
	record := &model.Workspace{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Where("id = ? OR slug = ?", name, name).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return record, ErrWorkspaceNotFound
		}

		return record, err
	}

	return record, nil
}

// Create implements the create of a new workspace, the principal becomes its
// owner.
func (s *Workspaces) Create(ctx context.Context, record *model.Workspace) error {
	if record.Slug == "" {
		slug, err := uniqueSlug(ctx, record.Name, s.slugTaken(""))

		if err != nil {
			return err
		}

		record.Slug = slug
	}

	if err := s.validate(ctx, record); err != nil {
		return err
	}

	if _, err := s.client.handle.NewInsert().
		Model(record).
		Exec(ctx); err != nil {
		return err
	}

	if s.client.principal == nil {
		return nil
	}

	if err := s.client.authz.Write(ctx, authz.TupleKey{
		Object:   "workspace:" + record.ID,
		Relation: model.OwnerPerm,
		Subject:  authzUserSubject(s.client.principal.ID),
	}); err != nil {
		// Without its owner nobody could reach the workspace again.
		_, _ = s.client.handle.NewDelete().
			Model((*model.Workspace)(nil)).
			Where("id = ?", record.ID).
			Exec(ctx)

		return err
	}

	return nil
}

// Update implements the update of an existing workspace.
func (s *Workspaces) Update(ctx context.Context, record *model.Workspace) error {
	if record.Slug == "" {
		slug, err := uniqueSlug(ctx, record.Name, s.slugTaken(record.ID))

		if err != nil {
			return err
		}

		record.Slug = slug
	}

	if err := s.validate(ctx, record); err != nil {
		return err
	}

	_, err := s.client.handle.NewUpdate().
		Model(record).
		Where("id = ?", record.ID).
		Exec(ctx)

	return err
}

// Delete implements the deletion of a workspace with its documents and the
// tuples of both.
func (s *Workspaces) Delete(ctx context.Context, name string) error {
	record, err := s.Show(ctx, name)

	if err != nil {
		return err
	}

	ids := []string{}

	if err := s.client.handle.NewSelect().
		Model((*model.Document)(nil)).
		Column("id").
		Where("workspace_id = ?", record.ID).
		Scan(ctx, &ids); err != nil {
		return err
	}

	if err := s.client.handle.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewDelete().
			Model((*model.Document)(nil)).
			Where("workspace_id = ?", record.ID).
			Exec(ctx); err != nil {
			return err
		}

		_, err := tx.NewDelete().
			Model((*model.Workspace)(nil)).
			Where("id = ?", record.ID).
			Exec(ctx)

		return err
	}); err != nil {
		return err
	}

	objects := []string{"workspace:" + record.ID}

	for _, id := range ids {
		objects = append(objects, "document:"+id)
	}

	return dropTuples(ctx, s.client.authz, objects...)
}

func (s *Workspaces) validate(ctx context.Context, record *model.Workspace) error {
	errs := validate.Errors{}

	if err := validation.Validate(
		record.Slug,
		validation.Required,
		validation.Length(3, 255),
		validation.By(s.unique(ctx, "slug", record.ID)),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "slug", Error: err})
	}

	if err := validation.Validate(
		record.Name,
		validation.Required,
		validation.Length(3, 255),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "name", Error: err})
	}

	if len(errs.Errors) > 0 {
		return errs
	}

	return nil
}

func (s *Workspaces) unique(ctx context.Context, key, id string) func(value interface{}) error {
	return func(value interface{}) error {
		val, _ := value.(string)

		q := s.client.handle.NewSelect().
			Model((*model.Workspace)(nil)).
			Where("? = ?", bun.Ident(key), val)

		if id != "" {
			q = q.Where("id != ?", id)
		}

		exists, err := q.Exists(ctx)

		if err != nil {
			return err
		}

		if exists {
			return errors.New("is already taken")
		}

		return nil
	}
}

func (s *Workspaces) slugTaken(id string) func(ctx context.Context, slug string) (bool, error) {
	return func(ctx context.Context, slug string) (bool, error) {
		q := s.client.handle.NewSelect().
			Model((*model.Workspace)(nil)).
			Where("slug = ?", slug)

		if id != "" {
			q = q.Where("id != ?", id)
		}

		return q.Exists(ctx)
	}
}

// ValidSort validates the given sorting column.
func (s *Workspaces) ValidSort(val string) (string, bool) {
	switch strings.ToLower(val) {
	case "slug":
		return "workspace.slug", true
	case "created":
		return "workspace.created_at", true
	case "updated":
		return "workspace.updated_at", true
	}

	return "workspace.name", true
}
