package v1

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/render"
	"github.com/gopad/gopad-api/pkg/queue"
)

// ListDeadLetters implements the v1.ServerInterface.
func (a *API) ListDeadLetters(w http.ResponseWriter, r *http.Request, params ListDeadLettersParams) {
	ctx := r.Context()
	sort, order, limit, offset, _ := listDeadLettersSorting(params)

	if limit <= 0 || limit > queue.MaxDeadLetterPage {
		limit = queue.MaxDeadLetterPage
	}

	records, total, err := queue.DeadPage(
		ctx,
		a.broker,
		sort,
		order == "desc",
		int(offset),
		int(limit),
	)

	if err != nil {
		slog.Error(
			"Failed to load dead letters",
			slog.Any("error", err),
			slog.String("action", "ListDeadLetters"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load dead letters"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]DeadLetter, len(records))

	for i, record := range records {
		payload[i] = convertDeadLetter(record)
	}

	render.JSON(w, r, DeadLettersResponse{
		Total:       total,
		Limit:       limit,
		Offset:      offset,
		DeadLetters: payload,
	})
}

// RetryDeadLetter implements the v1.ServerInterface.
func (a *API) RetryDeadLetter(w http.ResponseWriter, r *http.Request, sequence DeadLetterSequence) {
	err := a.broker.RetryDead(r.Context(), sequence)

	switch {
	case err == nil:
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Successfully retried dead letter"),
			Status:  ToPtr(http.StatusOK),
		})
	case errors.Is(err, queue.ErrDeadLetterNotFound):
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to find dead letter"),
			Status:  ToPtr(http.StatusNotFound),
		})
	case errors.Is(err, queue.ErrDeadLetterUnreadable):
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("The dead letter names no queue, it can only be discarded"),
			Status:  ToPtr(http.StatusUnprocessableEntity),
		})
	default:
		slog.Error(
			"Failed to retry dead letter",
			slog.Any("error", err),
			slog.String("action", "RetryDeadLetter"),
			slog.Uint64("sequence", sequence),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to retry dead letter"),
			Status:  ToPtr(http.StatusInternalServerError),
		})
	}
}

// DiscardDeadLetter implements the v1.ServerInterface.
func (a *API) DiscardDeadLetter(w http.ResponseWriter, r *http.Request, sequence DeadLetterSequence) {
	err := a.broker.DiscardDead(r.Context(), sequence)

	switch {
	case err == nil:
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Successfully discarded dead letter"),
			Status:  ToPtr(http.StatusOK),
		})
	case errors.Is(err, queue.ErrDeadLetterNotFound):
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to find dead letter"),
			Status:  ToPtr(http.StatusNotFound),
		})
	default:
		slog.Error(
			"Failed to discard dead letter",
			slog.Any("error", err),
			slog.String("action", "DiscardDeadLetter"),
			slog.Uint64("sequence", sequence),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to discard dead letter"),
			Status:  ToPtr(http.StatusInternalServerError),
		})
	}
}

func convertDeadLetter(record queue.DeadLetter) DeadLetter {
	out := DeadLetter{
		Sequence: record.Sequence,
		Queue:    record.Queue,
		Error:    record.Error,
		Attempts: int64(record.Attempts),
		FailedAt: record.FailedAt,
		Size:     int64(record.Size),
	}

	if record.Reason != "" {
		out.Reason = ToPtr(record.Reason)
	}

	if record.TraceID != "" {
		out.TraceId = ToPtr(record.TraceID)
	}

	return out
}

func listDeadLettersSorting(request ListDeadLettersParams) (string, string, int64, int64, string) {
	sort, limit, offset, search := toPageParams(
		request.Sort,
		request.Limit,
		request.Offset,
		nil,
	)

	order := ""

	if request.Order != nil {
		order = string(FromPtr(request.Order))
	}

	return sort, order, limit, offset, search
}
