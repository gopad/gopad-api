package v1

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/render"
	"github.com/gopad/gopad-api/pkg/middleware/current"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/validate"
)

// invalid answers 422 with the failed fields when the error is a validation
// error. It reports whether it has answered.
func (a *API) invalid(w http.ResponseWriter, r *http.Request, err error, what string) bool {
	v, ok := err.(validate.Errors)

	if !ok {
		return false
	}

	errs := make([]Validation, 0)

	for _, verr := range v.Errors {
		errs = append(errs, Validation{
			Field:   ToPtr(verr.Field),
			Message: ToPtr(verr.Error.Error()),
		})
	}

	a.RenderNotify(w, r, Notification{
		Status:  ToPtr(http.StatusUnprocessableEntity),
		Message: ToPtr("Failed to validate " + what),
		Errors:  ToPtr(errs),
	})

	return true
}

// ListWorkspaces implements the v1.ServerInterface.
func (a *API) ListWorkspaces(w http.ResponseWriter, r *http.Request, params ListWorkspacesParams) {
	ctx := r.Context()
	sort, limit, offset, search := toPageParams(params.Sort, params.Limit, params.Offset, params.Search)

	order := ""

	if params.Order != nil {
		order = string(FromPtr(params.Order))
	}

	records, count, err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Workspaces.List(
		ctx,
		model.ListParams{
			Sort:   sort,
			Order:  order,
			Limit:  limit,
			Offset: offset,
			Search: search,
		},
	)

	if err != nil {
		if a.undecidable(w, r, err) {
			return
		}

		slog.Error(
			"Failed to load workspaces",
			slog.Any("error", err),
			slog.String("action", "ListWorkspaces"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load workspaces"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]Workspace, len(records))
	for id, record := range records {
		payload[id] = a.convertWorkspace(record)
	}

	render.JSON(w, r, WorkspacesResponse{
		Total:      count,
		Limit:      limit,
		Offset:     offset,
		Workspaces: payload,
	})
}

// ShowWorkspace implements the v1.ServerInterface.
func (a *API) ShowWorkspace(w http.ResponseWriter, r *http.Request, _ WorkspaceID) {
	render.JSON(w, r, WorkspaceResponse(
		a.convertWorkspace(a.WorkspaceFromContext(r.Context())),
	))
}

// CreateWorkspace implements the v1.ServerInterface.
func (a *API) CreateWorkspace(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	body := &CreateWorkspaceBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		slog.Error(
			"Failed to decode request body",
			slog.Any("error", err),
			slog.String("action", "CreateWorkspace"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	record := &model.Workspace{
		Slug: FromPtr(body.Slug),
		Name: FromPtr(body.Name),
	}

	if err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Workspaces.Create(
		ctx,
		record,
	); err != nil {
		if a.invalid(w, r, err, "workspace") {
			return
		}

		slog.Error(
			"Failed to create workspace",
			slog.Any("error", err),
			slog.String("action", "CreateWorkspace"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to create workspace"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	render.JSON(w, r, WorkspaceResponse(
		a.convertWorkspace(record),
	))
}

// UpdateWorkspace implements the v1.ServerInterface.
func (a *API) UpdateWorkspace(w http.ResponseWriter, r *http.Request, _ WorkspaceID) {
	ctx := r.Context()
	record := a.WorkspaceFromContext(ctx)
	body := &UpdateWorkspaceBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		slog.Error(
			"Failed to decode request body",
			slog.Any("error", err),
			slog.String("workspace", record.ID),
			slog.String("action", "UpdateWorkspace"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	if body.Slug != nil {
		record.Slug = FromPtr(body.Slug)
	}

	if body.Name != nil {
		record.Name = FromPtr(body.Name)
	}

	if err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Workspaces.Update(
		ctx,
		record,
	); err != nil {
		if a.invalid(w, r, err, "workspace") {
			return
		}

		slog.Error(
			"Failed to update workspace",
			slog.Any("error", err),
			slog.String("workspace", record.ID),
			slog.String("action", "UpdateWorkspace"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to update workspace"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	render.JSON(w, r, WorkspaceResponse(
		a.convertWorkspace(record),
	))
}

// DeleteWorkspace implements the v1.ServerInterface.
func (a *API) DeleteWorkspace(w http.ResponseWriter, r *http.Request, _ WorkspaceID) {
	ctx := r.Context()
	record := a.WorkspaceFromContext(ctx)

	if err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Workspaces.Delete(
		ctx,
		record.ID,
	); err != nil {
		slog.Error(
			"Failed to delete workspace",
			slog.Any("error", err),
			slog.String("workspace", record.ID),
			slog.String("action", "DeleteWorkspace"),
		)

		a.RenderNotify(w, r, Notification{
			Status:  ToPtr(http.StatusBadRequest),
			Message: ToPtr("Failed to delete workspace"),
		})

		return
	}

	a.RenderNotify(w, r, Notification{
		Status:  ToPtr(http.StatusOK),
		Message: ToPtr("Successfully deleted workspace"),
	})
}

func (a *API) convertWorkspace(record *model.Workspace) Workspace {
	return Workspace{
		ID:        ToPtr(record.ID),
		Slug:      ToPtr(record.Slug),
		Name:      ToPtr(record.Name),
		CreatedAt: ToPtr(record.CreatedAt),
		UpdatedAt: ToPtr(record.UpdatedAt),
	}
}
