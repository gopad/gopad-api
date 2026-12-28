package v1

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/render"
	"github.com/gopad/gopad-api/pkg/middleware/current"
	"github.com/gopad/gopad-api/pkg/model"
)

// ListWorkspaceDocuments implements the v1.ServerInterface.
func (a *API) ListWorkspaceDocuments(w http.ResponseWriter, r *http.Request, _ WorkspaceID, params ListWorkspaceDocumentsParams) {
	ctx := r.Context()
	workspace := a.WorkspaceFromContext(ctx)
	sort, limit, offset, search := toPageParams(params.Sort, params.Limit, params.Offset, params.Search)

	order := ""

	if params.Order != nil {
		order = string(FromPtr(params.Order))
	}

	records, count, err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Documents.List(
		ctx,
		workspace,
		model.ListParams{
			Sort:   sort,
			Order:  order,
			Limit:  limit,
			Offset: offset,
			Search: search,
		},
	)

	if err != nil {
		slog.Error(
			"Failed to load documents",
			slog.Any("error", err),
			slog.String("workspace", workspace.ID),
			slog.String("action", "ListWorkspaceDocuments"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load documents"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]Document, len(records))
	for id, record := range records {
		payload[id] = a.convertDocument(record)
	}

	render.JSON(w, r, DocumentsResponse{
		Total:     count,
		Limit:     limit,
		Offset:    offset,
		Documents: payload,
	})
}

// ShowWorkspaceDocument implements the v1.ServerInterface.
func (a *API) ShowWorkspaceDocument(w http.ResponseWriter, r *http.Request, _ WorkspaceID, _ DocumentID) {
	render.JSON(w, r, DocumentResponse(
		a.convertDocument(a.DocumentFromContext(r.Context())),
	))
}

// CreateWorkspaceDocument implements the v1.ServerInterface.
func (a *API) CreateWorkspaceDocument(w http.ResponseWriter, r *http.Request, _ WorkspaceID) {
	ctx := r.Context()
	workspace := a.WorkspaceFromContext(ctx)
	body := &CreateDocumentBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		slog.Error(
			"Failed to decode request body",
			slog.Any("error", err),
			slog.String("workspace", workspace.ID),
			slog.String("action", "CreateWorkspaceDocument"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	record := &model.Document{
		Slug:    FromPtr(body.Slug),
		Title:   FromPtr(body.Title),
		Content: FromPtr(body.Content),
	}

	if err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Documents.Create(
		ctx,
		workspace,
		record,
	); err != nil {
		if a.invalid(w, r, err, "document") {
			return
		}

		slog.Error(
			"Failed to create document",
			slog.Any("error", err),
			slog.String("workspace", workspace.ID),
			slog.String("action", "CreateWorkspaceDocument"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to create document"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	render.JSON(w, r, DocumentResponse(
		a.convertDocument(record),
	))
}

// UpdateWorkspaceDocument implements the v1.ServerInterface.
func (a *API) UpdateWorkspaceDocument(w http.ResponseWriter, r *http.Request, _ WorkspaceID, _ DocumentID) {
	ctx := r.Context()
	record := a.DocumentFromContext(ctx)
	body := &UpdateDocumentBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		slog.Error(
			"Failed to decode request body",
			slog.Any("error", err),
			slog.String("document", record.ID),
			slog.String("action", "UpdateWorkspaceDocument"),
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

	if body.Title != nil {
		record.Title = FromPtr(body.Title)
	}

	if body.Content != nil {
		record.Content = FromPtr(body.Content)
	}

	if err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Documents.Update(
		ctx,
		record,
	); err != nil {
		if a.invalid(w, r, err, "document") {
			return
		}

		slog.Error(
			"Failed to update document",
			slog.Any("error", err),
			slog.String("document", record.ID),
			slog.String("action", "UpdateWorkspaceDocument"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to update document"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	render.JSON(w, r, DocumentResponse(
		a.convertDocument(record),
	))
}

// DeleteWorkspaceDocument implements the v1.ServerInterface.
func (a *API) DeleteWorkspaceDocument(w http.ResponseWriter, r *http.Request, _ WorkspaceID, _ DocumentID) {
	ctx := r.Context()
	workspace := a.WorkspaceFromContext(ctx)
	record := a.DocumentFromContext(ctx)

	if err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Documents.Delete(
		ctx,
		workspace,
		record.ID,
	); err != nil {
		slog.Error(
			"Failed to delete document",
			slog.Any("error", err),
			slog.String("document", record.ID),
			slog.String("action", "DeleteWorkspaceDocument"),
		)

		a.RenderNotify(w, r, Notification{
			Status:  ToPtr(http.StatusBadRequest),
			Message: ToPtr("Failed to delete document"),
		})

		return
	}

	a.RenderNotify(w, r, Notification{
		Status:  ToPtr(http.StatusOK),
		Message: ToPtr("Successfully deleted document"),
	})
}

func (a *API) convertDocument(record *model.Document) Document {
	return Document{
		ID:          ToPtr(record.ID),
		WorkspaceID: ToPtr(record.WorkspaceID),
		Slug:        ToPtr(record.Slug),
		Title:       ToPtr(record.Title),
		Content:     ToPtr(record.Content),
		CreatedAt:   ToPtr(record.CreatedAt),
		UpdatedAt:   ToPtr(record.UpdatedAt),
	}
}
