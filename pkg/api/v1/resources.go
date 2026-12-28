package v1

import (
	"context"
	"errors"

	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/store"
)

// PlatformObject is the object of the rules that only platform admins pass.
const PlatformObject = "platform:gopad"

// ruleObjectTypes are the record types a rule may name and their relations,
// the types of the authorization model.
var ruleObjectTypes = map[string][]string{
	"group":     {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"workspace": {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"document":  {model.OwnerPerm, model.AdminPerm, model.UserPerm},
}

// mutatingReads are operations that change state although they are GETs.
var mutatingReads = map[string]bool{}

// lookupOf adapts the show of a store, which finds a record by id or slug, to
// a Lookup: the record found must carry the value as id or as slug, so a slug
// that looks like an id never answers for an id. A type without a slug
// (slugOf nil) is reachable by id only.
func lookupOf[T any](
	missing error,
	show func(ctx context.Context, value string) (*T, error),
	idOf func(*T) string,
	slugOf func(*T) string,
) Lookup {
	return recordLookup[T]{missing: missing, show: show, idOf: idOf, slugOf: slugOf}
}

type recordLookup[T any] struct {
	missing error
	show    func(ctx context.Context, value string) (*T, error)
	idOf    func(*T) string
	slugOf  func(*T) string
}

func (l recordLookup[T]) find(ctx context.Context, value string, of func(*T) string) (any, string, error) {
	if of == nil {
		return nil, "", l.missing
	}

	record, err := l.show(ctx, value)

	if err != nil {
		return nil, "", err
	}

	if of(record) != value {
		return nil, "", l.missing
	}

	return record, l.idOf(record), nil
}

func (l recordLookup[T]) ByID(ctx context.Context, id string) (any, string, error) {
	return l.find(ctx, id, l.idOf)
}

func (l recordLookup[T]) BySlug(ctx context.Context, slug string) (any, string, error) {
	return l.find(ctx, slug, l.slugOf)
}

// resources is the table of this repository: which path parameter names which
// record, under which object type the relations are asked and how the record
// is found, below its parents. A type without a slug is reachable by id only.
func (a *API) resources() []Resource {
	// failing is the lookup of a record whose parent is missing.
	failing := func(missing error) Lookup {
		return lookupOf(missing, func(context.Context, string) (*model.Document, error) {
			return nil, missing
		}, func(*model.Document) string { return "" }, nil)
	}

	return []Resource{
		{
			Param: "group_id", Kind: "group", Name: "group", Key: groupContext, Missing: store.ErrGroupNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrGroupNotFound, a.storage.Groups.Show,
					func(r *model.Group) string { return r.ID }, func(r *model.Group) string { return r.Slug })
			},
		},
		{
			Param: "workspace_id", Kind: "workspace", Name: "workspace", Key: workspaceContext, Missing: store.ErrWorkspaceNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrWorkspaceNotFound, a.storage.Workspaces.Show,
					func(r *model.Workspace) string { return r.ID }, func(r *model.Workspace) string { return r.Slug })
			},
		},
		{
			// A document is only found inside the workspace of its path.
			Param: "document_id", Kind: "document", Name: "document", Key: documentContext, Missing: store.ErrDocumentNotFound,
			Lookup: func(ctx context.Context) Lookup {
				parent := a.WorkspaceFromContext(ctx)

				if parent == nil {
					return failing(store.ErrDocumentNotFound)
				}

				return lookupOf(store.ErrDocumentNotFound,
					func(ctx context.Context, v string) (*model.Document, error) {
						return a.storage.Documents.Show(ctx, parent, v)
					},
					func(r *model.Document) string { return r.ID }, func(r *model.Document) string { return r.Slug })
			},
		},
		{
			// Service accounts are reached through their own routes only,
			// their username is their slug.
			Param: "service_account_id", Name: "service account", Key: serviceAccountContext, Missing: store.ErrUserNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrUserNotFound, a.storage.Users.ShowServiceAccount,
					func(r *model.User) string { return r.ID }, func(r *model.User) string { return r.Username })
			},
		},
		{
			// User routes address people only, a service account is unknown
			// there. The username is the slug of a user.
			Param: "user_id", Name: "user", Key: userContext, Missing: store.ErrUserNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrUserNotFound,
					func(ctx context.Context, v string) (*model.User, error) {
						record, err := a.storage.Users.Show(ctx, v)

						if err == nil && record.Kind == model.UserKindService {
							return nil, store.ErrUserNotFound
						}

						return record, err
					},
					func(r *model.User) string { return r.ID }, func(r *model.User) string { return r.Username })
			},
		},
	}
}

// isNotFound reports whether the error is one of the not found errors of the
// parents of a record.
func isNotFound(err error) bool {
	return errors.Is(err, store.ErrWorkspaceNotFound)
}
