package v1

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gopad/gopad-api/pkg/authn"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// newcomer signs a user in at the issuer that the server does not know.
func (e *tokenEnv) newcomer(username, email string) string {
	e.t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), 10)
	require.NoError(e.t, err)
	require.NoError(e.t, e.issuer.SetPassword(context.Background(), "", username, email, string(hash), false))

	return e.session(&model.User{Email: email})
}

func TestFirstLoginProvisionsTheUser(t *testing.T) {
	env := newTokenEnv(t)
	bearer := env.newcomer("grace", "grace@example.com")

	res := env.do(bearer, http.MethodGet, "/profile/self", nil)
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), "grace")

	user, err := env.storage.Users.Show(context.Background(), "grace")
	require.NoError(t, err)
	require.True(t, user.Active)
	require.False(t, user.Admin)
	require.Equal(t, "grace@example.com", user.Email)

	// The next token finds the same user.
	require.Equal(t, http.StatusOK, env.do(env.newcomer("grace", "grace@example.com"), http.MethodGet, "/profile/self", nil).Code)

	_, count, err := env.storage.Users.List(context.Background(), model.ListParams{})
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
}

func TestPreprovisioningRefusesStrangers(t *testing.T) {
	env := newTokenEnvWith(t, func(cfg *config.Config) {
		cfg.Auth.Provision = config.ProvisionRequirePreprovisioned
	})

	require.Equal(t, http.StatusUnauthorized, env.do(env.newcomer("grace", "grace@example.com"), http.MethodGet, "/profile/self", nil).Code)

	// A user that exists is linked by its verified e-mail address.
	require.Equal(t, http.StatusOK, env.do(env.session(env.member), http.MethodGet, "/profile/self", nil).Code)
}

func TestLinkByDecidesWhichClaimFindsTheUser(t *testing.T) {
	env := newTokenEnvWith(t, func(cfg *config.Config) {
		cfg.Auth.LinkBy = []string{"username"}
		cfg.Auth.Provision = config.ProvisionRequirePreprovisioned
	})

	require.NoError(t, env.storage.Users.Create(context.Background(), &model.User{Username: "xavier", Email: "x@example.com", Active: true}))

	// The e-mail address of xavier matches, but only the username counts.
	require.Equal(t, http.StatusUnauthorized, env.do(env.newcomer("someone", "x@example.com"), http.MethodGet, "/profile/self", nil).Code)
	require.Equal(t, http.StatusOK, env.do(env.newcomer("member1", "elsewhere@example.com"), http.MethodGet, "/profile/self", nil).Code)
}

func TestInactiveUsersAreRefused(t *testing.T) {
	env := newTokenEnv(t)
	bearer := env.session(env.member)

	require.Equal(t, http.StatusOK, env.do(bearer, http.MethodGet, "/profile/self", nil).Code)

	member := *env.member
	member.Active = false
	require.NoError(t, env.storage.Users.Update(context.Background(), &member))

	// The answer for a user is remembered for a few seconds.
	env.api.linked = authn.NewCache[*model.User](time.Second, time.Now)

	require.Equal(t, http.StatusUnauthorized, env.do(bearer, http.MethodGet, "/profile/self", nil).Code)
}

func TestClaimsPromoteAdmins(t *testing.T) {
	env := newTokenEnvWith(t, func(cfg *config.Config) {
		cfg.Admin.Emails = []string{"*@ops.example.com"}
	})

	res := env.do(env.newcomer("sre", "sre@ops.example.com"), http.MethodGet, "/admin/dead-letters", nil)
	require.Equal(t, http.StatusOK, res.Code)

	res = env.do(env.newcomer("dev", "dev@example.com"), http.MethodGet, "/admin/dead-letters", nil)
	require.Equal(t, http.StatusForbidden, res.Code)
}

func TestOIDCTokenIsASessionAccessTokensAreNot(t *testing.T) {
	env := newTokenEnv(t)
	bearer := env.session(env.member)

	res := env.do(bearer, http.MethodPost, "/profile/tokens", map[string]any{"name": "ci"})
	require.Equal(t, http.StatusOK, res.Code)

	for _, bad := range []string{"", "Bearer", "not-a-token", "gpt_pat_invalid"} {
		require.Equal(t, http.StatusUnauthorized, env.do(bad, http.MethodGet, "/profile/self", nil).Code, bad)
	}
}

// A token issued by the command line authenticates against the router.
func TestIssuedPersonalTokenAuthenticates(t *testing.T) {
	env := newTokenEnv(t)

	_, secret, err := env.storage.Tokens.Issue(context.Background(), env.admin, "terraform", "", time.Time{}, time.Hour)
	require.NoError(t, err)

	require.Equal(t, http.StatusOK, env.do(secret, http.MethodGet, "/groups", nil).Code)
	require.Equal(t, http.StatusOK, env.do(secret, http.MethodGet, "/admin/dead-letters", nil).Code)
	require.Equal(t, http.StatusForbidden, env.do(secret, http.MethodGet, "/profile/tokens", nil).Code, "a token never lists tokens")

	_, _, err = env.storage.Tokens.Issue(context.Background(), env.admin, "late", "", time.Now().Add(2*time.Hour), time.Hour)
	require.Error(t, err)
}
