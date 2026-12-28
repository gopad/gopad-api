package v1

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/store"
)

// PlatformObject is the object of the rules that only platform admins pass.
const PlatformObject = "platform:gopad"

// ruleObjectTypes are the record types a rule may name and their relations,
// the types of the authorization model.
var ruleObjectTypes = map[string][]string{
	"group": {model.OwnerPerm, model.AdminPerm, model.UserPerm},
}

// mutatingReads are operations that change state although they are GETs.
var mutatingReads = map[string]bool{}

// recordID returns the id of the loaded record of the given type, or the one
// of the path when it is none: a path may name a record by its slug, the
// relationship tuples always hold the id.
func (a *API) recordID(ctx context.Context, kind, fallback string) string {
	if kind == "group" {
		if record := a.GroupFromContext(ctx); record != nil {
			return record.ID
		}
	}

	return fallback
}

// resource describes how the record of one path parameter is loaded.
type resource struct {
	name     string
	key      contextKey
	notFound error
	load     func(ctx context.Context, id string) (any, error)
}

// resourceFor returns how to load the record a path parameter names.
func (a *API) resourceFor(_ context.Context, param string) (*resource, bool) {
	switch param {
	case "group_id":
		return &resource{"group", groupContext, store.ErrGroupNotFound, func(ctx context.Context, id string) (any, error) {
			return a.storage.Groups.Show(ctx, id)
		}}, true
	case "service_account_id":
		return &resource{"service account", serviceAccountContext, store.ErrUserNotFound, func(ctx context.Context, id string) (any, error) {
			return a.storage.Users.ShowServiceAccount(ctx, id)
		}}, true
	case "user_id":
		// User routes address people only, service accounts are reached
		// through their own routes and a user route answers 404 for them.
		return &resource{"user", userContext, store.ErrUserNotFound, func(ctx context.Context, id string) (any, error) {
			record, err := a.storage.Users.Show(ctx, id)

			if err == nil && record.Kind == model.UserKindService {
				return nil, store.ErrUserNotFound
			}

			return record, err
		}}, true
	}

	return nil, false
}

// Resources loads the records the path of an operation names, parent first,
// and puts them into the context for the handler. A record that is missing
// answers 404, a path parameter without a loader is not an error.
func (a *API) Resources(ctx context.Context, r *http.Request, op *Operation) (context.Context, int, string) {
	for _, param := range op.Params {
		res, ok := a.resourceFor(ctx, param)

		if !ok {
			continue
		}

		id := chi.URLParam(r, param)
		record, err := res.load(ctx, id)

		if err != nil {
			if errors.Is(err, res.notFound) {
				return ctx, http.StatusNotFound, "Failed to find " + res.name
			}

			slog.Error(
				"Failed to load "+res.name,
				slog.Any("error", err),
				slog.String("operation", op.ID),
				slog.String("param", param),
			)

			return ctx, http.StatusInternalServerError, "Failed to load " + res.name
		}

		ctx = context.WithValue(ctx, res.key, record)
	}

	return ctx, 0, ""
}
