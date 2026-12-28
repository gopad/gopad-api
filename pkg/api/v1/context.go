package v1

import (
	"context"

	"github.com/gopad/gopad-api/pkg/model"
)

// contextKey provides a type for use with context.WithValue.
type contextKey string

const (
	groupContext contextKey = "group"
	userContext  contextKey = "user"

	serviceAccountContext contextKey = "service_account"
)

// GroupFromContext is used to get the requested group from the context.
func (a *API) GroupFromContext(ctx context.Context) *model.Group {
	record, ok := ctx.Value(groupContext).(*model.Group)

	if !ok {
		return nil
	}

	return record
}

// UserFromContext is used to get the requested user from the context.
func (a *API) UserFromContext(ctx context.Context) *model.User {
	record, ok := ctx.Value(userContext).(*model.User)

	if !ok {
		return nil
	}

	return record
}

// ServiceAccountFromContext is used to get the requested service account from
// the context.
func (a *API) ServiceAccountFromContext(ctx context.Context) *model.User {
	record, ok := ctx.Value(serviceAccountContext).(*model.User)

	if !ok {
		return nil
	}

	return record
}
