package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/middleware/current"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/queue"
	"github.com/stretchr/testify/require"
)

func deadLetterServer(t *testing.T, user *model.User) (http.Handler, queue.Broker) {
	t.Helper()

	broker, err := queue.New(config.Queue{
		Driver:    config.QueueDriverEmbedded,
		Embedded:  config.QueueEmbedded{Store: config.QueueStoreMemory},
		DLQMaxAge: time.Hour,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	api := New(&config.Config{}, nil, nil, nil, nil, newTestStore(t, &fakeChecker{}), broker)

	spec, err := GetSpec()
	require.NoError(t, err)

	authorizer, err := api.Authorizer(spec, "/api/v1")
	require.NoError(t, err)

	router := chi.NewRouter()
	router.Use(current.Middleware)
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			current.SetUser(r.Context(), user)
			next.ServeHTTP(w, r)
		})
	})
	router.Route("/api/v1", func(r chi.Router) {
		HandlerWithOptions(api, ChiServerOptions{
			BaseRouter:  r,
			Middlewares: []MiddlewareFunc{authorizer.Middleware},
		})
	})

	return router, broker
}

func do(handler http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1"+path, nil))

	return rec
}

func TestDeadLettersAreForPlatformAdminsOnly(t *testing.T) {
	handler, _ := deadLetterServer(t, &model.User{ID: "u1", Active: true})

	for _, call := range [][2]string{
		{http.MethodGet, "/admin/dead-letters"},
		{http.MethodPost, "/admin/dead-letters/1/retry"},
		{http.MethodDelete, "/admin/dead-letters/1"},
	} {
		require.Equal(t, http.StatusForbidden, do(handler, call[0], call[1]).Code, call[1])
	}
}

func TestDeadLetterLifecycle(t *testing.T) {
	handler, broker := deadLetterServer(t, &model.User{ID: "u1", Active: true, Admin: true})
	ctx := context.Background()

	queue.SetRetryDelay(10 * time.Millisecond)
	t.Cleanup(func() { queue.SetRetryDelay(30 * time.Second) })

	stop, err := broker.Work(ctx, "mail", func(context.Context, []byte) error {
		return queue.Permanent(errors.New("mailbox full"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "mail", "m1", []byte("secret body")))
	require.NoError(t, broker.Enqueue(ctx, "mail", "m2", []byte("another")))

	require.Eventually(t, func() bool {
		count, err := broker.CountDead(ctx)

		return err == nil && count == 2
	}, 10*time.Second, 20*time.Millisecond)

	rec := do(handler, http.MethodGet, "/admin/dead-letters?sort=size&order=desc&limit=1")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "secret body")

	var page DeadLettersResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	require.EqualValues(t, 2, page.Total)
	require.Len(t, page.DeadLetters, 1)
	require.Equal(t, "mail", page.DeadLetters[0].Queue)
	require.Contains(t, page.DeadLetters[0].Error, "mailbox full")
	require.EqualValues(t, len("secret body"), page.DeadLetters[0].Size)

	require.Equal(t, http.StatusInternalServerError, do(handler, http.MethodGet, "/admin/dead-letters?sort=payload").Code)

	first := page.DeadLetters[0].Sequence

	// A discarded dead letter is gone, a second discard finds nothing.
	require.Equal(t, http.StatusOK, do(handler, http.MethodDelete, fmt.Sprintf("/admin/dead-letters/%d", first)).Code)
	require.Equal(t, http.StatusNotFound, do(handler, http.MethodDelete, fmt.Sprintf("/admin/dead-letters/%d", first)).Code)
	require.Equal(t, http.StatusNotFound, do(handler, http.MethodPost, fmt.Sprintf("/admin/dead-letters/%d/retry", first)).Code)

	letters, err := broker.DeadLetters(ctx, 10, 0)
	require.NoError(t, err)
	require.Len(t, letters, 1)

	// A retried one goes back to its queue, the permanent error sends it
	// to the dead letters again as a new entry.
	require.Equal(t, http.StatusOK, do(handler, http.MethodPost, fmt.Sprintf("/admin/dead-letters/%d/retry", letters[0].Sequence)).Code)

	require.Eventually(t, func() bool {
		again, err := broker.DeadLetters(ctx, 10, 0)

		return err == nil && len(again) == 1 && again[0].Sequence != letters[0].Sequence
	}, 10*time.Second, 20*time.Millisecond)
}
