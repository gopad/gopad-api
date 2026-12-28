package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/metrics"
	"github.com/gopad/gopad-api/pkg/middleware/current"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

// fakeChecker answers every check from a table and fails for the object
// "group:broken".
type fakeChecker struct {
	authz.Checker

	allowed map[string]bool
	calls   []string
}

func (f *fakeChecker) Check(_ context.Context, subject, relation, object string) (bool, error) {
	key := subject + " " + relation + " " + object
	f.calls = append(f.calls, key)

	if object == "group:broken" {
		return false, errors.New("backend down")
	}

	return f.allowed[key], nil
}

func newTestStore(t *testing.T, checker authz.Checker) *store.Store {
	t.Helper()

	dir := t.TempDir()

	storage, err := store.NewStore(
		config.Database{
			Driver:  "sqlite3",
			Name:    filepath.Join(dir, "gopad.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
		},
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		nil,
		checker,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = storage.Close() })

	_, err = storage.Migrate(context.Background())
	require.NoError(t, err)

	return storage
}

// stub answers every operation of the tests with 200 and the ids of the
// records the authorization put into the context.
type stub struct {
	ServerInterface

	api *API
}

func (s stub) answer(w http.ResponseWriter, r *http.Request) {
	out := map[string]string{}

	if g := s.api.GroupFromContext(r.Context()); g != nil {
		out["group"] = g.ID
	}

	if u := s.api.UserFromContext(r.Context()); u != nil {
		out["user"] = u.ID
	}

	render.JSON(w, r, out)
}

func (s stub) ShowGroup(w http.ResponseWriter, r *http.Request, _ GroupID) { s.answer(w, r) }
func (s stub) ShowUser(w http.ResponseWriter, r *http.Request, _ UserID)   { s.answer(w, r) }
func (s stub) ListGroups(w http.ResponseWriter, r *http.Request, _ ListGroupsParams) {
	s.answer(w, r)
}
func (s stub) CreateGroup(w http.ResponseWriter, r *http.Request) { s.answer(w, r) }
func (s stub) ShowAuthConfig(w http.ResponseWriter, r *http.Request) {
	s.answer(w, r)
}

// scoped is a spec with one operation per kind of rule, it lets the table
// test a relation on an object, which no operation of the contract uses yet.
func scoped(t *testing.T, rule map[string]any) *openapi3.T {
	t.Helper()

	return &openapi3.T{
		Paths: openapi3.NewPaths(openapi3.WithPath("/groups/{group_id}", &openapi3.PathItem{
			Get: &openapi3.Operation{
				OperationID: "ShowGroup",
				Extensions:  map[string]any{"x-authz": rule},
			},
		})),
	}
}

func TestEveryOperationHasAuthz(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	rules, err := AuthzRules(spec)
	require.NoError(t, err)

	count := 0

	for path, item := range spec.Paths.Map() {
		for method, operation := range item.Operations() {
			count++

			rule, ok := rules[OperationKey(method, path)]
			require.True(t, ok, "%s %s has no rule", method, path)
			require.Equal(t, operation.OperationID, rule.Operation)

			if rule.Public {
				require.NotNil(t, operation.Security, "%s is public and needs security: []", operation.OperationID)
				require.Empty(t, *operation.Security, "%s is public and needs security: []", operation.OperationID)
			}

			for _, check := range rule.Checks() {
				if objectType(check.Object) == platformType {
					continue
				}

				for _, name := range placeholders(check.Object) {
					require.Contains(t, path, "{"+name+"}", "%s names {%s} which its path lacks", operation.OperationID, name)
				}
			}
		}
	}

	require.Len(t, rules, count)
}

func TestOperationWithoutAuthzFails(t *testing.T) {
	spec := &openapi3.T{
		Paths: openapi3.NewPaths(openapi3.WithPath("/x", &openapi3.PathItem{
			Get: &openapi3.Operation{OperationID: "Missing"},
		})),
	}

	_, err := AuthzRules(spec)
	require.ErrorContains(t, err, "Missing")
}

func TestParseAuthz(t *testing.T) {
	tests := []struct {
		name  string
		value any
		fail  string
	}{
		{"public", map[string]any{"public": true}, ""},
		{"authenticated", map[string]any{"authenticated": true}, ""},
		{"list", map[string]any{"authenticated": true, "list": "group"}, ""},
		{"relation", map[string]any{"relation": "admin", "object": "group:{group_id}"}, ""},
		{"also", map[string]any{"relation": "admin", "object": "platform:gopad", "also": []any{map[string]any{"relation": "user", "object": "group:{group_id}"}}}, ""},
		{"session", map[string]any{"authenticated": true, "session": true}, ""},
		{"public session", map[string]any{"public": true, "session": true}, "no session"},
		{"json", json.RawMessage(`{"public": true}`), ""},
		{"missing", nil, "missing"},
		{"empty", map[string]any{}, "exactly one"},
		{"two kinds", map[string]any{"public": true, "authenticated": true}, "exactly one"},
		{"unknown key", map[string]any{"public": true, "publc": true}, "unknown key"},
		{"relation only", map[string]any{"relation": "admin"}, "relation and an object"},
		{"bad object", map[string]any{"relation": "admin", "object": "group"}, "<type>:<id>"},
		{"list alone", map[string]any{"public": true, "list": "group"}, "needs authenticated"},
		{"also alone", map[string]any{"authenticated": true, "also": []any{}}, ""},
		{"bad also", map[string]any{"relation": "admin", "object": "group:{id}", "also": []any{map[string]any{"relation": "x"}}}, "relation and an object"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseAuthz("Op", tt.value)

			if tt.fail == "" {
				require.NoError(t, err)
				return
			}

			require.ErrorContains(t, err, tt.fail)
		})
	}
}

func TestAuthorizer(t *testing.T) {
	checker := &fakeChecker{allowed: map[string]bool{}}
	storage := newTestStore(t, checker)
	ctx := context.Background()

	owner := &model.User{Username: "owner", Email: "owner@example.com", Password: "secret", Active: true}
	require.NoError(t, storage.Users.Create(ctx, owner))

	admin := &model.User{Username: "boss", Email: "boss@example.com", Password: "secret", Active: true, Admin: true}
	require.NoError(t, storage.Users.Create(ctx, admin))

	group := &model.Group{Name: "devs"}
	require.NoError(t, storage.WithPrincipal(admin).Groups.Create(ctx, group))

	api := New(&config.Config{}, metrics.New(metrics.WithNamespace("test")), nil, nil, nil, storage, nil)

	checker.allowed["user:"+owner.ID+" admin group:"+group.ID] = true

	contract, err := GetSpec()
	require.NoError(t, err)

	tests := []struct {
		name   string
		spec   *openapi3.T
		path   string
		user   *model.User
		status int
		body   string
	}{
		{"public without user", contract, "/auth/config", nil, http.StatusOK, ""},
		{"authenticated without user", contract, "/groups", nil, http.StatusUnauthorized, ""},
		{"list for user", contract, "/groups", owner, http.StatusOK, ""},
		{"platform denied", contract, "/groups/" + group.ID, owner, http.StatusForbidden, ""},
		{"platform allowed loads record", contract, "/groups/" + group.ID, admin, http.StatusOK, group.ID},
		{"platform allowed loads user", contract, "/users/" + owner.ID, admin, http.StatusOK, owner.ID},
		{"platform missing record", contract, "/groups/nope", admin, http.StatusNotFound, ""},
		{"relation allowed", scoped(t, map[string]any{"relation": "admin", "object": "group:{group_id}"}), "/groups/" + group.ID, owner, http.StatusOK, group.ID},
		{"relation denied is 404", scoped(t, map[string]any{"relation": "admin", "object": "group:{group_id}"}), "/groups/" + group.ID, admin, http.StatusNotFound, ""},
		{"relation backend error is unavailable", scoped(t, map[string]any{"relation": "admin", "object": "group:broken"}), "/groups/" + group.ID, owner, http.StatusServiceUnavailable, ""},
		{"also backend error is unavailable", scoped(t, map[string]any{"relation": "admin", "object": "group:{group_id}", "also": []any{map[string]any{"relation": "admin", "object": "group:broken"}}}), "/groups/" + group.ID, owner, http.StatusServiceUnavailable, ""},
		{"also all must hold", scoped(t, map[string]any{"relation": "admin", "object": "group:{group_id}", "also": []any{map[string]any{"relation": "owner", "object": "group:{group_id}"}}}), "/groups/" + group.ID, owner, http.StatusNotFound, ""},
		{"platform and relation", scoped(t, map[string]any{"relation": "admin", "object": "platform:gopad", "also": []any{map[string]any{"relation": "admin", "object": "group:{group_id}"}}}), "/groups/" + group.ID, owner, http.StatusForbidden, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authorizer, err := api.Authorizer(tt.spec, "/api/v1")
			require.NoError(t, err)

			router := chi.NewRouter()
			router.Use(current.Middleware)
			router.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if tt.user != nil {
						current.SetUser(r.Context(), tt.user)
					}

					next.ServeHTTP(w, r)
				})
			})

			router.Route("/api/v1", func(r chi.Router) {
				HandlerWithOptions(stub{api: api}, ChiServerOptions{
					BaseRouter:  r,
					Middlewares: []MiddlewareFunc{authorizer.Middleware},
				})
			})

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1"+tt.path, nil))

			require.Equal(t, tt.status, rec.Code, rec.Body.String())

			if tt.body != "" {
				require.Contains(t, rec.Body.String(), tt.body)
			}
		})
	}
}

func TestAuthorizerCountsUndecidableChecks(t *testing.T) {
	storage := newTestStore(t, &fakeChecker{})
	registry := metrics.New(metrics.WithNamespace("test"))
	api := New(&config.Config{}, registry, nil, nil, nil, storage, nil)

	user := &model.User{Username: "owner", Email: "owner@example.com", Password: "secret", Active: true}
	require.NoError(t, storage.Users.Create(context.Background(), user))

	group := &model.Group{Name: "devs"}
	require.NoError(t, storage.WithPrincipal(user).Groups.Create(context.Background(), group))

	authorizer, err := api.Authorizer(scoped(t, map[string]any{"relation": "admin", "object": "group:broken"}), "/api/v1")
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
		HandlerWithOptions(stub{api: api}, ChiServerOptions{BaseRouter: r, Middlewares: []MiddlewareFunc{authorizer.Middleware}})
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/groups/"+group.ID, nil))

	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.InDelta(t, 1, testutil.ToFloat64(api.authzErrors.WithLabelValues("admin")), 0)
}

func TestAuthorizerUnknownOperationFailsClosed(t *testing.T) {
	storage := newTestStore(t, &fakeChecker{})
	api := New(&config.Config{}, nil, nil, nil, nil, storage, nil)

	authorizer, err := api.Authorizer(&openapi3.T{Paths: openapi3.NewPaths()}, "/api/v1")
	require.NoError(t, err)

	router := chi.NewRouter()
	router.Use(current.Middleware)
	router.With(authorizer.Middleware).Get("/api/v1/other", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/other", nil))

	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestResolveObject(t *testing.T) {
	router := chi.NewRouter()

	var got string
	var ok bool

	router.Get("/g/{group_id}", func(_ http.ResponseWriter, r *http.Request) {
		got, ok = resolveObject(r, "group:{group_id}")
	})

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/g/abc", nil))
	require.True(t, ok)
	require.Equal(t, "group:abc", got)
}

func placeholders(object string) []string {
	out := []string{}

	for {
		start := strings.Index(object, "{")

		if start < 0 {
			return out
		}

		end := strings.Index(object[start:], "}")
		out = append(out, object[start+1:start+end])
		object = object[start+end+1:]
	}
}

func TestSessionOperations(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	rules, err := AuthzRules(spec)
	require.NoError(t, err)

	got := make([]string, 0)

	for _, rule := range rules {
		if rule.Session {
			got = append(got, rule.Operation)
		}
	}

	require.ElementsMatch(t, []string{
		"ListProfileTokens", "CreateProfileToken", "DeleteProfileToken",
		"ListServiceAccounts", "CreateServiceAccount", "ShowServiceAccount", "UpdateServiceAccount", "DeleteServiceAccount",
		"ListServiceAccountTokens", "CreateServiceAccountToken", "DeleteServiceAccountToken",
	}, got)
}
