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

// Documents provides all database operations related to documents. Every
// operation is scoped to a workspace, a document of another workspace is not
// found.
type Documents struct {
	client *Store
}

// List implements the listing of the documents of a workspace.
func (s *Documents) List(ctx context.Context, workspace *model.Workspace, params model.ListParams) ([]*model.Document, int64, error) {
	records := make([]*model.Document, 0)

	q := s.client.handle.NewSelect().
		Model(&records).
		Where("document.workspace_id = ?", workspace.ID)

	if val, ok := s.ValidSort(params.Sort); ok {
		q = q.Order(strings.Join([]string{val, sortOrder(params.Order)}, " "))
	}

	if params.Search != "" {
		term := "%" + strings.ReplaceAll(params.Search, "*", "%") + "%"

		q = q.WhereGroup(" AND ", func(q *bun.SelectQuery) *bun.SelectQuery {
			return q.Where("document.slug LIKE ?", term).WhereOr("document.title LIKE ?", term)
		})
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

// Show implements the details of a document of the workspace, named by id or
// slug.
func (s *Documents) Show(ctx context.Context, workspace *model.Workspace, name string) (*model.Document, error) {
	record := &model.Document{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Where("workspace_id = ?", workspace.ID).
		Where("id = ? OR slug = ?", name, name).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return record, ErrDocumentNotFound
		}

		return record, err
	}

	return record, nil
}

// Create implements the create of a new document in the workspace, which
// becomes its parent for the authorization.
func (s *Documents) Create(ctx context.Context, workspace *model.Workspace, record *model.Document) error {
	record.WorkspaceID = workspace.ID

	if record.Slug == "" {
		slug, err := uniqueSlug(ctx, record.Title, s.slugTaken(workspace.ID, ""))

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

	if err := s.client.authz.Write(ctx, authz.TupleKey{
		Object:   "document:" + record.ID,
		Relation: "parent",
		Subject:  "workspace:" + workspace.ID,
	}); err != nil {
		_, _ = s.client.handle.NewDelete().
			Model((*model.Document)(nil)).
			Where("id = ?", record.ID).
			Exec(ctx)

		return err
	}

	return nil
}

// Update implements the update of an existing document.
func (s *Documents) Update(ctx context.Context, record *model.Document) error {
	if record.Slug == "" {
		slug, err := uniqueSlug(ctx, record.Title, s.slugTaken(record.WorkspaceID, record.ID))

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
		Where("workspace_id = ?", record.WorkspaceID).
		Exec(ctx)

	return err
}

// Delete implements the deletion of a document and its tuples.
func (s *Documents) Delete(ctx context.Context, workspace *model.Workspace, name string) error {
	record, err := s.Show(ctx, workspace, name)

	if err != nil {
		return err
	}

	if _, err := s.client.handle.NewDelete().
		Model((*model.Document)(nil)).
		Where("id = ?", record.ID).
		Where("workspace_id = ?", workspace.ID).
		Exec(ctx); err != nil {
		return err
	}

	return dropTuples(ctx, s.client.authz, "document:"+record.ID)
}

func (s *Documents) validate(ctx context.Context, record *model.Document) error {
	errs := validate.Errors{}

	if err := validation.Validate(
		record.Slug,
		validation.Required,
		validation.Length(3, 255),
		validation.By(func(value interface{}) error {
			val, _ := value.(string)
			taken, err := s.slugTaken(record.WorkspaceID, record.ID)(ctx, val)

			if err != nil {
				return err
			}

			if taken {
				return errors.New("is already taken")
			}

			return nil
		}),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "slug", Error: err})
	}

	if err := validation.Validate(
		record.Title,
		validation.Required,
		validation.Length(1, 255),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "title", Error: err})
	}

	if len(errs.Errors) > 0 {
		return errs
	}

	return nil
}

func (s *Documents) slugTaken(workspaceID, id string) func(ctx context.Context, slug string) (bool, error) {
	return func(ctx context.Context, slug string) (bool, error) {
		q := s.client.handle.NewSelect().
			Model((*model.Document)(nil)).
			Where("workspace_id = ?", workspaceID).
			Where("slug = ?", slug)

		if id != "" {
			q = q.Where("id != ?", id)
		}

		return q.Exists(ctx)
	}
}

// ValidSort validates the given sorting column.
func (s *Documents) ValidSort(val string) (string, bool) {
	switch strings.ToLower(val) {
	case "slug":
		return "document.slug", true
	case "created":
		return "document.created_at", true
	case "updated":
		return "document.updated_at", true
	}

	return "document.title", true
}
