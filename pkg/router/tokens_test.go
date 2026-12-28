package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	v1 "github.com/gopad/gopad-api/pkg/api/v1"
	"github.com/gopad/gopad-api/pkg/authn"
	"github.com/gopad/gopad-api/pkg/authn/dex"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/metrics"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/gopad/gopad-api/pkg/upload"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

type tokenServer struct {
	t       *testing.T
	mux     *chi.Mux
	storage *store.Store
	admin   *model.User
	person  *model.User
	issuer  *dex.Embedded
}

func newTokenServer(t *testing.T) *tokenServer {
	t.Helper()

	return newTokenServerWith(t, nil)
}

// newTokenServerWith changes the configuration before the server is built.
func newTokenServerWith(t *testing.T, mutate func(*config.Config)) *tokenServer {
	t.Helper()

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

	admin := &model.User{Username: "boss", Email: "boss@example.com", Password: "secret", Active: true, Admin: true}
	require.NoError(t, storage.Users.Create(context.Background(), admin))

	person := &model.User{Username: "alice", Email: "alice@example.com", Password: "secret", Active: true}
	require.NoError(t, storage.Users.Create(context.Background(), person))

	cfg.Server.Host = "http://gopad.test"
	cfg.Auth.Mode = config.AuthModeEmbedded
	cfg.Auth.Dex.LocalUsers = true
	cfg.Auth.Dex.Storage.Driver = "memory"

	if mutate != nil {
		mutate(cfg)
	}

	issuer, err := dex.New(context.Background(), cfg, cfg.Database, dex.Options{PasswordGrant: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	require.NoError(t, err)
	t.Cleanup(issuer.Close)

	issuers, err := authn.Issuers(cfg)
	require.NoError(t, err)

	identity, err := authn.New(issuers, issuer.Client())
	require.NoError(t, err)

	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), 10)
	require.NoError(t, err)

	for _, user := range []*model.User{admin, person} {
		require.NoError(t, issuer.SetPassword(context.Background(), "", user.Username, user.Email, string(hash), false))
	}

	mux, err := Server(cfg, metrics.New(metrics.WithNamespace("test")), identity, issuers, nil, uploads, storage, nil)
	require.NoError(t, err)

	return &tokenServer{t: t, mux: mux, storage: storage, admin: admin, person: person, issuer: issuer}
}

func (s *tokenServer) do(method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	s.t.Helper()

	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))

	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	for key, value := range header {
		req.Header.Set(key, value)
	}

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	return rec
}

// testPassword is the password of the local users of the test issuer.
const testPassword = "correct-horse-battery"

// session signs the user in at the embedded issuer and returns the access
// token, the credential of a signed in person.
func (s *tokenServer) session(user *model.User) map[string]string {
	s.t.Helper()

	res, err := s.issuer.Client().PostForm(s.issuer.Issuer()+"/token", url.Values{
		"grant_type": {"password"},
		"client_id":  {authn.WebClientID},
		"username":   {user.Email},
		"password":   {testPassword},
		"scope":      {"openid email profile groups"},
	})
	require.NoError(s.t, err)

	defer func() { _ = res.Body.Close() }()

	var body struct {
		AccessToken string `json:"access_token"`
	}

	require.NoError(s.t, json.NewDecoder(res.Body).Decode(&body))
	require.NotEmpty(s.t, body.AccessToken)

	return bearer(body.AccessToken)
}

func bearer(secret string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + secret}
}

func (s *tokenServer) createToken(owner *model.User, body string) v1.AccessTokenCreated {
	s.t.Helper()

	rec := s.do(http.MethodPost, "/profile/tokens", body, s.session(owner))
	require.Equal(s.t, http.StatusOK, rec.Code, rec.Body.String())

	var created v1.AccessTokenCreated
	require.NoError(s.t, json.Unmarshal(rec.Body.Bytes(), &created))

	return created
}

func TestPersonalAccessTokenLifecycle(t *testing.T) {
	s := newTokenServer(t)

	created := s.createToken(s.person, `{"name":"laptop"}`)

	require.True(t, strings.HasPrefix(created.Token, "gpt_pat_"))
	require.Equal(t, "laptop", created.Name)
	require.Equal(t, "write", string(created.Scope))
	require.NotNil(t, created.ExpiresAt)

	// The token acts as its owner.
	rec := s.do(http.MethodGet, "/profile/self", "", bearer(created.Token))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), s.person.Username)

	// The list never shows the secret again.
	rec = s.do(http.MethodGet, "/profile/tokens", "", s.session(s.person))
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), created.Token)
	require.Contains(t, rec.Body.String(), created.Prefix)

	// Someone else cannot see or revoke it.
	rec = s.do(http.MethodDelete, "/profile/tokens/"+created.ID, "", s.session(s.admin))
	require.Equal(t, http.StatusNotFound, rec.Code)

	rec = s.do(http.MethodDelete, "/profile/tokens/"+created.ID, "", s.session(s.person))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = s.do(http.MethodGet, "/profile/self", "", bearer(created.Token))
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAccessTokensCannotManageTokens(t *testing.T) {
	s := newTokenServer(t)

	created := s.createToken(s.admin, `{"name":"admin token"}`)
	auth := bearer(created.Token)

	for _, call := range []struct{ method, path, body string }{
		{http.MethodPost, "/profile/tokens", `{"name":"child"}`},
		{http.MethodDelete, "/profile/tokens/" + created.ID, ""},
		{http.MethodGet, "/profile/tokens", ""},
	} {
		rec := s.do(call.method, call.path, call.body, auth)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", call.method, call.path, rec.Body.String())
	}

	// It still reads like its owner, an admin, here a platform operation that is no session one.
	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/users", "", auth).Code)

	// And it still works, it was not revoked by the attempt.
	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/profile/self", "", auth).Code)
}

func TestReadScopeOnlyReads(t *testing.T) {
	s := newTokenServer(t)

	created := s.createToken(s.person, `{"name":"ro","scope":"read"}`)
	auth := bearer(created.Token)

	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/profile/self", "", auth).Code)
	require.Equal(t, http.StatusForbidden, s.do(http.MethodPut, "/profile/self", `{"fullname":"x"}`, auth).Code)
}

func TestTokenNeverExceedsItsOwner(t *testing.T) {
	s := newTokenServer(t)

	created := s.createToken(s.person, `{"name":"alice"}`)
	auth := bearer(created.Token)

	// A person's token reaches no platform operation, the same as the person.
	for _, path := range []string{"/admin/dead-letters", "/groups/any"} {
		require.Equal(t, http.StatusForbidden, s.do(http.MethodGet, path, "", auth).Code, path)
	}

	// An owner that lost the admin flag loses it for the token at once.
	adminToken := s.createToken(s.admin, `{"name":"boss"}`)
	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/users", "", bearer(adminToken.Token)).Code)

	s.admin.Admin = false
	s.admin.Password = ""
	require.NoError(t, s.storage.Users.Update(context.Background(), s.admin))

	require.Equal(t, http.StatusForbidden, s.do(http.MethodGet, "/service-accounts", "", bearer(adminToken.Token)).Code)
}

func TestInvalidTokensAreRefused(t *testing.T) {
	s := newTokenServer(t)

	created := s.createToken(s.person, `{"name":"a"}`)

	// Garbage, the shape of a token, a token in the header of the API key.
	for name, header := range map[string]map[string]string{
		"garbage":    bearer("gpt_pat_nope"),
		"jwt shaped": bearer("abc.def.ghi"),
		"wrong sum":  bearer(created.Token[:len(created.Token)-1] + "x"),
	} {
		require.Equal(t, http.StatusUnauthorized, s.do(http.MethodGet, "/profile/self", "", header).Code, name)
	}

	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/profile/self", "", map[string]string{"X-API-Key": created.Token}).Code)

	// Expired.
	_, err := s.storage.Handle().NewUpdate().
		Model((*model.UserToken)(nil)).
		Set("expires_at = ?", time.Now().Add(-time.Minute).UTC()).
		Where("id = ?", created.ID).
		Exec(context.Background())
	require.NoError(t, err)

	require.Equal(t, http.StatusUnauthorized, s.do(http.MethodGet, "/profile/self", "", bearer(created.Token)).Code)

	// Deactivated owner.
	fresh := s.createToken(s.person, `{"name":"b"}`)
	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/profile/self", "", bearer(fresh.Token)).Code)

	s.person.Active = false
	s.person.Password = ""
	require.NoError(t, s.storage.Users.Update(context.Background(), s.person))

	require.Equal(t, http.StatusUnauthorized, s.do(http.MethodGet, "/profile/self", "", bearer(fresh.Token)).Code)
}

func TestTokenValidationAnswers422(t *testing.T) {
	s := newTokenServer(t)

	for _, body := range []string{
		`{"name":""}`,
		`{"name":"x","expires_at":"2001-01-01T00:00:00Z"}`,
		fmt.Sprintf(`{"name":"x","expires_at":%q}`, time.Now().AddDate(5, 0, 0).Format(time.RFC3339)),
	} {
		rec := s.do(http.MethodPost, "/profile/tokens", body, s.session(s.person))
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, "%s: %s", body, rec.Body.String())
	}
}

func TestServiceAccounts(t *testing.T) {
	s := newTokenServer(t)

	// Only platform admins manage them.
	require.Equal(t, http.StatusForbidden, s.do(http.MethodGet, "/service-accounts", "", s.session(s.person)).Code)
	require.Equal(t, http.StatusForbidden, s.do(http.MethodPost, "/service-accounts", `{"username":"bot"}`, s.session(s.person)).Code)

	rec := s.do(http.MethodPost, "/service-accounts", `{"username":"deploy-bot","fullname":"Deploy bot"}`, s.session(s.admin))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var account v1.ServiceAccount
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &account))
	require.True(t, account.Active)

	// It does not show up as a person.
	rec = s.do(http.MethodGet, "/users", "", s.session(s.admin))
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), "deploy-bot")
	require.Equal(t, http.StatusNotFound, s.do(http.MethodGet, "/users/"+account.ID, "", s.session(s.admin)).Code)

	// A password is no credential, whatever the scheme.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth("boss", testPassword)
	require.Equal(t, http.StatusUnauthorized, s.do(http.MethodGet, "/profile/self", "", map[string]string{"Authorization": req.Header.Get("Authorization")}).Code)

	rec = s.do(http.MethodPost, "/service-accounts/"+account.ID+"/tokens", `{"name":"ci"}`, s.session(s.admin))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var created v1.AccessTokenCreated
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	require.True(t, strings.HasPrefix(created.Token, "gpt_sat_"))

	// It acts as a user without the platform.
	auth := bearer(created.Token)
	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/profile/self", "", auth).Code)
	require.Equal(t, http.StatusForbidden, s.do(http.MethodGet, "/service-accounts", "", auth).Code)
	require.Equal(t, http.StatusForbidden, s.do(http.MethodGet, "/groups/any", "", auth).Code)

	rec = s.do(http.MethodGet, "/service-accounts/"+account.ID+"/tokens", "", s.session(s.admin))
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), created.Token)

	// Deactivation ends the access immediately.
	rec = s.do(http.MethodPut, "/service-accounts/"+account.ID, `{"active":false}`, s.session(s.admin))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, http.StatusUnauthorized, s.do(http.MethodGet, "/profile/self", "", auth).Code)

	// Revoking and deleting.
	other := s.do(http.MethodPost, "/service-accounts/"+account.ID+"/tokens", `{"name":"two"}`, s.session(s.admin))
	require.Equal(t, http.StatusOK, other.Code)

	var second v1.AccessTokenCreated
	require.NoError(t, json.Unmarshal(other.Body.Bytes(), &second))

	require.Equal(t, http.StatusOK, s.do(http.MethodDelete, "/service-accounts/"+account.ID+"/tokens/"+second.ID, "", s.session(s.admin)).Code)
	// Revoking is idempotent, an unknown token is not found.
	require.Equal(t, http.StatusOK, s.do(http.MethodDelete, "/service-accounts/"+account.ID+"/tokens/"+second.ID, "", s.session(s.admin)).Code)
	require.Equal(t, http.StatusNotFound, s.do(http.MethodDelete, "/service-accounts/"+account.ID+"/tokens/unknown", "", s.session(s.admin)).Code)

	require.Equal(t, http.StatusOK, s.do(http.MethodDelete, "/service-accounts/"+account.ID, "", s.session(s.admin)).Code)
	require.NotEqual(t, http.StatusOK, s.do(http.MethodDelete, "/service-accounts/"+account.ID+"/tokens/"+second.ID, "", s.session(s.admin)).Code)
}

func TestTokenNeverReachesTheLogs(t *testing.T) {
	var logs bytes.Buffer

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	s := newTokenServer(t)
	created := s.createToken(s.person, `{"name":"quiet"}`)

	s.do(http.MethodGet, "/profile/self", "", bearer(created.Token))
	s.do(http.MethodGet, "/profile/self", "", bearer(created.Token[:len(created.Token)-1]+"x"))

	require.NotContains(t, logs.String(), created.Token)
	require.NotContains(t, logs.String(), created.Token[len("gpt_pat_"):])
	require.Contains(t, logs.String(), created.ID)
}
