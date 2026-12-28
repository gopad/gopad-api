package v1

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/render"
	"github.com/gopad/gopad-api/pkg/middleware/current"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/gopad/gopad-api/pkg/validate"
)

// sessionOnly refuses a request that was authenticated by an access token:
// tokens are created, changed and revoked by a signed in person, never by a
// token, so a leaked token cannot mint or hide others.
func (a *API) sessionOnly(w http.ResponseWriter, r *http.Request) bool {
	if current.GetToken(r.Context()) == nil {
		return true
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Access tokens cannot manage access tokens"),
		Status:  ToPtr(http.StatusForbidden),
	})

	return false
}

// ListProfileTokens implements the v1.ServerInterface.
func (a *API) ListProfileTokens(w http.ResponseWriter, r *http.Request, params ListProfileTokensParams) {
	sort, limit, offset, _ := toPageParams(params.Sort, params.Limit, params.Offset, nil)

	order := ""

	if params.Order != nil {
		order = string(FromPtr(params.Order))
	}

	a.listTokens(w, r, current.GetUser(r.Context()), "ListProfileTokens", model.ListParams{
		Sort:   sort,
		Order:  order,
		Limit:  limit,
		Offset: offset,
	})
}

// CreateProfileToken implements the v1.ServerInterface.
func (a *API) CreateProfileToken(w http.ResponseWriter, r *http.Request) {
	if !a.sessionOnly(w, r) {
		return
	}

	principal := current.GetUser(r.Context())

	a.createToken(w, r, principal, principal, "CreateProfileToken")
}

// DeleteProfileToken implements the v1.ServerInterface.
func (a *API) DeleteProfileToken(w http.ResponseWriter, r *http.Request, tokenID TokenID) {
	if !a.sessionOnly(w, r) {
		return
	}

	a.revokeToken(w, r, current.GetUser(r.Context()).ID, tokenID, "DeleteProfileToken")
}

// ListServiceAccounts implements the v1.ServerInterface.
func (a *API) ListServiceAccounts(w http.ResponseWriter, r *http.Request, params ListServiceAccountsParams) {
	ctx := r.Context()
	sort, limit, offset, search := toPageParams(params.Sort, params.Limit, params.Offset, params.Search)

	order := ""

	if params.Order != nil {
		order = string(FromPtr(params.Order))
	}

	records, count, err := a.storage.ServiceAccounts.List(ctx, model.ListParams{
		Sort:   sort,
		Order:  order,
		Limit:  limit,
		Offset: offset,
		Search: search,
	})

	if err != nil {
		slog.Error(
			"Failed to load service accounts",
			slog.Any("error", err),
			slog.String("action", "ListServiceAccounts"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load service accounts"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]ServiceAccount, len(records))

	for i, record := range records {
		payload[i] = convertServiceAccount(record)
	}

	render.JSON(w, r, ServiceAccountsResponse{
		Total:           count,
		Limit:           limit,
		Offset:          offset,
		ServiceAccounts: payload,
	})
}

// ShowServiceAccount implements the v1.ServerInterface.
func (a *API) ShowServiceAccount(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	render.JSON(w, r, ServiceAccountResponse(
		convertServiceAccount(a.ServiceAccountFromContext(r.Context())),
	))
}

// CreateServiceAccount implements the v1.ServerInterface.
func (a *API) CreateServiceAccount(w http.ResponseWriter, r *http.Request) {
	if !a.sessionOnly(w, r) {
		return
	}

	body := &CreateServiceAccountBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	record := &model.User{
		Username: body.Username,
	}

	if body.Fullname != nil {
		record.Fullname = FromPtr(body.Fullname)
	}

	if err := a.storage.ServiceAccounts.Create(r.Context(), record); err != nil {
		if a.renderValidation(w, r, err, "service account") {
			return
		}

		slog.Error(
			"Failed to create service account",
			slog.Any("error", err),
			slog.String("action", "CreateServiceAccount"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to create service account"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	render.JSON(w, r, ServiceAccountResponse(
		convertServiceAccount(record),
	))
}

// UpdateServiceAccount implements the v1.ServerInterface.
func (a *API) UpdateServiceAccount(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	if !a.sessionOnly(w, r) {
		return
	}

	record := a.ServiceAccountFromContext(r.Context())
	body := &UpdateServiceAccountBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	if body.Fullname != nil {
		record.Fullname = FromPtr(body.Fullname)
	}

	if body.Active != nil {
		record.Active = FromPtr(body.Active)
	}

	if err := a.storage.ServiceAccounts.Update(r.Context(), record); err != nil {
		if a.renderValidation(w, r, err, "service account") {
			return
		}

		slog.Error(
			"Failed to update service account",
			slog.Any("error", err),
			slog.String("account", record.ID),
			slog.String("action", "UpdateServiceAccount"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to update service account"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	render.JSON(w, r, ServiceAccountResponse(
		convertServiceAccount(record),
	))
}

// DeleteServiceAccount implements the v1.ServerInterface.
func (a *API) DeleteServiceAccount(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	if !a.sessionOnly(w, r) {
		return
	}

	record := a.ServiceAccountFromContext(r.Context())

	if err := a.storage.ServiceAccounts.Delete(r.Context(), record.ID); err != nil {
		slog.Error(
			"Failed to delete service account",
			slog.Any("error", err),
			slog.String("account", record.ID),
			slog.String("action", "DeleteServiceAccount"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to delete service account"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Successfully deleted service account"),
		Status:  ToPtr(http.StatusOK),
	})
}

// ListServiceAccountTokens implements the v1.ServerInterface.
func (a *API) ListServiceAccountTokens(w http.ResponseWriter, r *http.Request, _ ServiceAccountID, params ListServiceAccountTokensParams) {
	sort, limit, offset, _ := toPageParams(params.Sort, params.Limit, params.Offset, nil)

	order := ""

	if params.Order != nil {
		order = string(FromPtr(params.Order))
	}

	a.listTokens(w, r, a.ServiceAccountFromContext(r.Context()), "ListServiceAccountTokens", model.ListParams{
		Sort:   sort,
		Order:  order,
		Limit:  limit,
		Offset: offset,
	})
}

// CreateServiceAccountToken implements the v1.ServerInterface.
func (a *API) CreateServiceAccountToken(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	if !a.sessionOnly(w, r) {
		return
	}

	a.createToken(
		w,
		r,
		a.ServiceAccountFromContext(r.Context()),
		current.GetUser(r.Context()),
		"CreateServiceAccountToken",
	)
}

// DeleteServiceAccountToken implements the v1.ServerInterface.
func (a *API) DeleteServiceAccountToken(w http.ResponseWriter, r *http.Request, _ ServiceAccountID, tokenID TokenID) {
	if !a.sessionOnly(w, r) {
		return
	}

	a.revokeToken(w, r, a.ServiceAccountFromContext(r.Context()).ID, tokenID, "DeleteServiceAccountToken")
}

func (a *API) listTokens(w http.ResponseWriter, r *http.Request, owner *model.User, action string, params model.ListParams) {
	records, count, err := a.storage.Tokens.List(r.Context(), owner.ID, params)

	if err != nil {
		slog.Error(
			"Failed to load access tokens",
			slog.Any("error", err),
			slog.String("action", action),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load access tokens"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]AccessToken, len(records))

	for i, record := range records {
		payload[i] = convertAccessToken(record)
	}

	render.JSON(w, r, AccessTokensResponse{
		Total:  count,
		Limit:  params.Limit,
		Offset: params.Offset,
		Tokens: payload,
	})
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request, owner, creator *model.User, action string) {
	body := &CreateAccessTokenBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	params := store.CreateToken{
		Owner:       owner,
		CreatedBy:   creator.ID,
		Name:        body.Name,
		MaxLifetime: a.config.Auth.Token.MaxLifetime,
	}

	if body.Scope != nil {
		params.Scope = string(FromPtr(body.Scope))
	}

	if body.ExpiresAt != nil {
		params.ExpiresAt = FromPtr(body.ExpiresAt)
	}

	record, secret, err := a.storage.Tokens.Create(r.Context(), params)

	if err != nil {
		if a.renderValidation(w, r, err, "access token") {
			return
		}

		slog.Error(
			"Failed to create access token",
			slog.Any("error", err),
			slog.String("action", action),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to create access token"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	slog.Info(
		"Created access token",
		slog.String("token", record.ID),
		slog.String("owner", owner.ID),
		slog.String("creator", creator.ID),
		slog.String("scope", record.Scope),
	)

	render.JSON(w, r, AccessTokenCreatedResponse{
		Token:  convertAccessToken(record),
		Secret: secret,
	})
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request, ownerID, tokenID, action string) {
	if err := a.storage.Tokens.Revoke(r.Context(), ownerID, tokenID); err != nil {
		if errors.Is(err, store.ErrTokenNotFound) {
			a.RenderNotify(w, r, Notification{
				Message: ToPtr("Failed to find access token"),
				Status:  ToPtr(http.StatusNotFound),
			})

			return
		}

		slog.Error(
			"Failed to revoke access token",
			slog.Any("error", err),
			slog.String("action", action),
			slog.String("token", tokenID),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to revoke access token"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	slog.Info(
		"Revoked access token",
		slog.String("token", tokenID),
		slog.String("owner", ownerID),
	)

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Successfully revoked access token"),
		Status:  ToPtr(http.StatusOK),
	})
}

// renderValidation answers a validation error of the store and reports
// whether it was one.
func (a *API) renderValidation(w http.ResponseWriter, r *http.Request, err error, kind string) bool {
	var v validate.Errors

	if !errors.As(err, &v) {
		return false
	}

	errs := make([]Validation, 0, len(v.Errors))

	for _, verr := range v.Errors {
		errs = append(errs, Validation{
			Field:   ToPtr(verr.Field),
			Message: ToPtr(verr.Error.Error()),
		})
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Failed to validate " + kind),
		Status:  ToPtr(http.StatusUnprocessableEntity),
		Errors:  ToPtr(errs),
	})

	return true
}

func convertAccessToken(record *model.AccessToken) AccessToken {
	out := AccessToken{
		ID:        record.ID,
		Name:      record.Name,
		Prefix:    record.Prefix,
		Kind:      AccessTokenKind(record.Kind),
		Scope:     AccessTokenScope(record.Scope),
		CreatedAt: record.CreatedAt,
	}

	if !record.ExpiresAt.IsZero() {
		out.ExpiresAt = ToPtr(record.ExpiresAt)
	}

	if !record.LastUsedAt.IsZero() {
		out.LastUsedAt = ToPtr(record.LastUsedAt)
	}

	return out
}

func convertServiceAccount(record *model.User) ServiceAccount {
	out := ServiceAccount{
		ID:        record.ID,
		Username:  record.Username,
		Active:    record.Active,
		CreatedAt: ToPtr(record.CreatedAt),
		UpdatedAt: ToPtr(record.UpdatedAt),
	}

	if record.Fullname != "" {
		out.Fullname = ToPtr(record.Fullname)
	}

	return out
}
