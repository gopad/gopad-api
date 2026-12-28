package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/metrics"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/gopad/gopad-api/pkg/upload"
	"github.com/stretchr/testify/require"
)

func TestServerRoutesTheContract(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Upload.Path = filepath.Join(dir, "uploads")

	uploads, err := upload.NewFileUpload(cfg.Upload)
	require.NoError(t, err)

	storage, err := store.NewStore(
		config.Database{
			Driver:  "sqlite3",
			Name:    filepath.Join(dir, "gopad.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
		},
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		uploads,
		nil,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = storage.Close() })

	_, err = storage.Migrate(context.Background())
	require.NoError(t, err)

	mux, err := Server(cfg, metrics.New(metrics.WithNamespace("test")), nil, nil, nil, uploads, storage, nil)
	require.NoError(t, err)

	tests := []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/api/v1/groups", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/groups/x/users", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/users", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/profile/self", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))

		require.Equal(t, tt.status, rec.Code, "%s %s: %s", tt.method, tt.path, rec.Body.String())
	}

	// A public operation needs no credential.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/config", nil))
	require.Equal(t, http.StatusOK, rec.Code)
}
