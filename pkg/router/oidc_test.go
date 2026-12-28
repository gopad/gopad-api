package router

import (
	"context"
	"net/http"
	"testing"

	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// newcomer signs a user in at the issuer that the server does not know yet.
func (s *tokenServer) newcomer(username, email string) map[string]string {
	s.t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), 10)
	require.NoError(s.t, err)
	require.NoError(s.t, s.issuer.SetPassword(context.Background(), "", username, email, string(hash), false))

	return s.session(&model.User{Email: email})
}

func TestFirstLoginProvisionsTheUser(t *testing.T) {
	s := newTokenServer(t)

	rec := s.do(http.MethodGet, "/profile/self", "", s.newcomer("grace", "grace@example.com"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "grace")

	user, err := s.storage.Users.Show(context.Background(), "grace")
	require.NoError(t, err)
	require.True(t, user.Active)
	require.False(t, user.Admin)
	require.Equal(t, "grace@example.com", user.Email)

	// The next token finds the same user.
	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/profile/self", "", s.newcomer("grace", "grace@example.com")).Code)

	_, count, err := s.storage.Users.List(context.Background(), model.ListParams{})
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
}

func TestPreprovisioningRefusesStrangers(t *testing.T) {
	s := newTokenServerWith(t, func(cfg *config.Config) {
		cfg.Auth.Provision = config.ProvisionRequirePreprovisioned
	})

	require.Equal(t, http.StatusUnauthorized, s.do(http.MethodGet, "/profile/self", "", s.newcomer("grace", "grace@example.com")).Code)

	// A user that exists is linked by its verified e-mail address.
	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/profile/self", "", s.session(s.person)).Code)
}

func TestLinkByDecidesWhichClaimFindsTheUser(t *testing.T) {
	s := newTokenServerWith(t, func(cfg *config.Config) {
		cfg.Auth.LinkBy = []string{"username"}
		cfg.Auth.Provision = config.ProvisionRequirePreprovisioned
	})

	// A user with another username is a stranger, whatever its e-mail address.
	require.Equal(t, http.StatusUnauthorized, s.do(http.MethodGet, "/profile/self", "", s.newcomer("someone", "someone@example.com")).Code)
	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/profile/self", "", s.newcomer(s.person.Username, "elsewhere@example.com")).Code)
}

func TestClaimsPromoteAdmins(t *testing.T) {
	s := newTokenServerWith(t, func(cfg *config.Config) {
		cfg.Admin.Emails = []string{"*@ops.example.com"}
	})

	require.Equal(t, http.StatusOK, s.do(http.MethodGet, "/service-accounts", "", s.newcomer("sre", "sre@ops.example.com")).Code)
	require.Equal(t, http.StatusForbidden, s.do(http.MethodGet, "/service-accounts", "", s.newcomer("dev", "dev@example.com")).Code)
}

func TestBadCredentialsAreRefused(t *testing.T) {
	s := newTokenServer(t)

	for _, bad := range []string{"", "Bearer", "not-a-token", "gpt_pat_invalid"} {
		rec := s.do(http.MethodGet, "/profile/self", "", map[string]string{"Authorization": "Bearer " + bad})
		require.Equal(t, http.StatusUnauthorized, rec.Code, bad)
	}

	// The token of an issuer is a session: it can manage access tokens.
	rec := s.do(http.MethodPost, "/profile/tokens", `{"name":"ci"}`, s.session(s.person))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}
