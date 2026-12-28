package command

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/metrics"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/router"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/gopad/gopad-api/pkg/upload"
	"github.com/stretchr/testify/require"
)

func tokenFixture(t *testing.T) (*store.Store, *config.Config, http.Handler) {
	t.Helper()

	dir := t.TempDir()
	conf := config.Defaults()
	conf.Upload.Path = filepath.Join(dir, "uploads")

	uploads, err := upload.NewFileUpload(conf.Upload)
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

	admin := &model.User{Username: conf.Admin.Username, Email: "admin@example.com", Password: "secret", Active: true, Admin: true}
	require.NoError(t, storage.Users.Create(context.Background(), admin))

	handler, err := router.Server(conf, metrics.New(metrics.WithNamespace("test")), nil, nil, nil, uploads, storage, nil)
	require.NoError(t, err)

	return storage, conf, handler
}

func call(handler http.Handler, secret, path string) int {
	req := httptest.NewRequest(http.MethodGet, "/api/v1"+path, nil)
	req.Header.Set("Authorization", "Bearer "+secret)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec.Code
}

func TestTokenCreateAuthenticatesAgainstTheRouter(t *testing.T) {
	storage, conf, handler := tokenFixture(t)
	ctx := context.Background()

	// The bootstrap admin is the default owner, and the token acts as it.
	secret, err := createAccessToken(ctx, storage, conf, "", "terraform", "", 0)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(secret, "gpt_"))
	require.Equal(t, http.StatusOK, call(handler, secret, "/users"))
	require.Equal(t, http.StatusOK, call(handler, secret, "/profile/self"))

	// Not a session operation.
	require.Equal(t, http.StatusForbidden, call(handler, secret, "/profile/tokens"))

	// The read scope is kept.
	reader, err := createAccessToken(ctx, storage, conf, "admin", "ro", "read", time.Hour)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, call(handler, reader, "/users"))

	// It lists without a secret and revokes at once.
	var out bytes.Buffer
	require.NoError(t, listAccessTokens(ctx, storage, conf, "", &out))
	require.Contains(t, out.String(), "terraform")
	require.NotContains(t, out.String(), secret)

	owner, err := storage.Users.Show(ctx, conf.Admin.Username)
	require.NoError(t, err)

	records, _, err := storage.Tokens.List(ctx, owner.ID, model.ListParams{})
	require.NoError(t, err)
	require.Len(t, records, 2)

	for _, record := range records {
		if record.Name == "terraform" {
			require.NoError(t, revokeAccessToken(ctx, storage, conf, "", record.ID))
		}
	}

	require.Equal(t, http.StatusUnauthorized, call(handler, secret, "/users"))
	require.Equal(t, http.StatusOK, call(handler, reader, "/users"))
}

func TestTokenCreateCapsTheLifetime(t *testing.T) {
	storage, conf, _ := tokenFixture(t)
	conf.Auth.Token.MaxLifetime = 24 * time.Hour

	_, err := createAccessToken(context.Background(), storage, conf, "", "long", "write", 1000*time.Hour)
	require.NoError(t, err)

	owner, err := storage.Users.Show(context.Background(), conf.Admin.Username)
	require.NoError(t, err)

	records, _, err := storage.Tokens.List(context.Background(), owner.ID, model.ListParams{})
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.WithinDuration(t, time.Now().Add(24*time.Hour), records[0].ExpiresAt, time.Minute)
}

func TestTokenCreateRejectsUnknownUserAndScope(t *testing.T) {
	storage, conf, _ := tokenFixture(t)
	ctx := context.Background()

	_, err := createAccessToken(ctx, storage, conf, "nobody", "x", "write", 0)
	require.Error(t, err)

	_, err = createAccessToken(ctx, storage, conf, "", "x", "admin", 0)
	require.Error(t, err)
}
