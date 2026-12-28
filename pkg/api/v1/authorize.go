package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/middleware/current"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/prometheus/client_golang/prometheus"
)

// Authorization of operations. Every operation of the OpenAPI contract
// declares what it needs in `x-authz` and nothing else decides:
//
//	x-authz: {relation: admin, object: "group:{group_id}"}   path parameter
//	x-authz: {relation: admin, object: "platform:gopad"}     platform admins
//	x-authz: {relation: .., object: "..", also: [{relation: .., object: ".."}]}
//	                                                         more rules that all must hold
//	x-authz: {authenticated: true}                           any signed in user
//	x-authz: {authenticated: true, list: group}              a list the handler scopes
//	x-authz: {public: true}                                  anyone, without a token
//	x-authz: {authenticated: true, session: true}            only a session, an access token is refused
//
// {name} is a path parameter. The subject is `user:<id>` of the signed in
// user. A denied resource answers 404, like one that does not exist, a denied
// platform operation 403. A check the backend cannot decide answers 503 for
// every kind of rule, is logged and counted. Whatever else cannot be decided
// (no rule, unknown route, missing user) never lets the request through.
// `session: true` marks an operation that hands out or manages credentials
// (tokens, refresh): a request authenticated by an access token is refused
// with 403.

const (
	// platformType is the object type of the operations of platform admins.
	// Platform admins are users flagged as such (and the bootstrap admin), not
	// tuples, so the type is answered by the principal and never by the backend.
	platformType = "platform"

	// platformAdmin is the relation of the platform admins.
	platformAdmin = "admin"
)

// AuthzCheck is a relation to an object, the object may name path parameters
// as {name}.
type AuthzCheck struct {
	Relation string
	Object   string
}

// AuthzRule is the parsed x-authz of an operation.
type AuthzRule struct {
	// Operation is the id of the operation the rule belongs to.
	Operation string

	// Public is an operation anyone may call without a token, it also
	// declares `security: []`.
	Public bool

	// Authenticated is an operation any signed in user may call.
	Authenticated bool

	// List is the object type of a list the handler scopes to the caller.
	List string

	// Check is the primary rule of an operation on an object.
	Check AuthzCheck

	// Also are further rules that must hold after the primary one.
	Also []AuthzCheck

	// Session operations hand out or manage credentials and are for sessions
	// only, a request authenticated by an access token is refused.
	Session bool
}

// Checks returns the primary rule followed by the further ones, empty for an
// operation that needs no relation.
func (r AuthzRule) Checks() []AuthzCheck {
	if r.Check.Relation == "" {
		return nil
	}

	return append([]AuthzCheck{r.Check}, r.Also...)
}

// Describe returns a short, human readable form of the rule.
func (r AuthzRule) Describe() string {
	switch {
	case r.Public:
		return "public"
	case r.Authenticated && r.List != "":
		return "authenticated (list " + r.List + ")" + r.sessionSuffix()
	case r.Authenticated:
		return "authenticated" + r.sessionSuffix()
	}

	parts := make([]string, 0, 1+len(r.Also))

	for _, check := range r.Checks() {
		parts = append(parts, check.Relation+" "+check.Object)
	}

	return strings.Join(parts, " + ") + r.sessionSuffix()
}

func (r AuthzRule) sessionSuffix() string {
	if r.Session {
		return ", session only"
	}

	return ""
}

var (
	authzKeys = []string{"public", "authenticated", "list", "relation", "object", "also", "session"}
	alsoKeys  = []string{"relation", "object"}
)

// OperationKey builds the key of an operation, the method and the path as
// written in the contract.
func OperationKey(method, path string) string {
	return strings.ToUpper(method) + " " + path
}

// ParseAuthz reads the x-authz extension of an operation, a missing or
// malformed one is an error and never an implicit allow.
func ParseAuthz(operation string, value any) (AuthzRule, error) {
	rule := AuthzRule{Operation: operation}

	raw, err := asMap(value)

	if err != nil {
		return rule, fmt.Errorf("operation %s: x-authz is missing or not a mapping", operation)
	}

	if err := knownKeys(operation, raw, authzKeys); err != nil {
		return rule, err
	}

	rule.Public, _ = raw["public"].(bool)
	rule.Authenticated, _ = raw["authenticated"].(bool)
	rule.List, _ = raw["list"].(string)
	rule.Session, _ = raw["session"].(bool)
	rule.Check.Relation, _ = raw["relation"].(string)
	rule.Check.Object, _ = raw["object"].(string)

	if also, ok := raw["also"]; ok {
		items, ok := also.([]any)

		if !ok {
			return rule, fmt.Errorf("operation %s: x-authz also is not a list", operation)
		}

		for _, item := range items {
			entry, err := asMap(item)

			if err != nil {
				return rule, fmt.Errorf("operation %s: x-authz also entry is not a mapping", operation)
			}

			if err := knownKeys(operation, entry, alsoKeys); err != nil {
				return rule, err
			}

			check := AuthzCheck{}
			check.Relation, _ = entry["relation"].(string)
			check.Object, _ = entry["object"].(string)

			if err := validCheck(operation, check); err != nil {
				return rule, err
			}

			rule.Also = append(rule.Also, check)
		}
	}

	kinds := 0

	if rule.Public {
		kinds++
	}

	if rule.Authenticated {
		kinds++
	}

	if rule.Check.Relation != "" || rule.Check.Object != "" {
		kinds++

		if err := validCheck(operation, rule.Check); err != nil {
			return rule, err
		}
	}

	if kinds != 1 {
		return rule, fmt.Errorf("operation %s: x-authz needs exactly one of public, authenticated or relation with object", operation)
	}

	if rule.Session && rule.Public {
		return rule, fmt.Errorf("operation %s: x-authz a public operation has no session", operation)
	}

	if rule.List != "" && !rule.Authenticated {
		return rule, fmt.Errorf("operation %s: x-authz list needs authenticated", operation)
	}

	if len(rule.Also) > 0 && rule.Check.Relation == "" {
		return rule, fmt.Errorf("operation %s: x-authz also needs a relation with object", operation)
	}

	return rule, nil
}

func asMap(value any) (map[string]any, error) {
	switch v := value.(type) {
	case map[string]any:
		return v, nil
	case json.RawMessage:
		out := map[string]any{}

		if err := json.Unmarshal(v, &out); err != nil {
			return nil, err
		}

		return out, nil
	}

	return nil, errors.New("not a mapping")
}

// knownKeys refuses a key that no rule has: a misspelled one would be read as
// a rule that is not there and authorize less than the contract says.
func knownKeys(operation string, raw map[string]any, known []string) error {
	for key := range raw {
		if !slices.Contains(known, key) {
			return fmt.Errorf("operation %s: x-authz has the unknown key %q", operation, key)
		}
	}

	return nil
}

func validCheck(operation string, check AuthzCheck) error {
	if check.Relation == "" || check.Object == "" {
		return fmt.Errorf("operation %s: x-authz rule needs a relation and an object", operation)
	}

	if objectType(check.Object) == "" {
		return fmt.Errorf("operation %s: x-authz object %q is not <type>:<id>", operation, check.Object)
	}

	return nil
}

// objectType returns the type of an object like "group:{group_id}".
func objectType(object string) string {
	kind, id, ok := strings.Cut(object, ":")

	if !ok || kind == "" || id == "" {
		return ""
	}

	return kind
}

// AuthzRules reads the rules of every operation of the contract by method and
// path, an operation without a valid rule is an error.
func AuthzRules(spec *openapi3.T) (map[string]AuthzRule, error) {
	rules := map[string]AuthzRule{}

	for path, item := range spec.Paths.Map() {
		for method, operation := range item.Operations() {
			rule, err := ParseAuthz(operation.OperationID, operation.Extensions["x-authz"])

			if err != nil {
				return nil, err
			}

			rules[OperationKey(method, path)] = rule
		}
	}

	return rules, nil
}

// SortedKeys returns the keys of the rules ordered by path and then method.
func SortedKeys(rules map[string]AuthzRule) []string {
	keys := make([]string, 0, len(rules))

	for key := range rules {
		keys = append(keys, key)
	}

	sort.Slice(keys, func(i, j int) bool {
		mi, pi, _ := strings.Cut(keys[i], " ")
		mj, pj, _ := strings.Cut(keys[j], " ")

		if pi != pj {
			return pi < pj
		}

		return mi < mj
	})

	return keys
}

// Authorizer enforces the x-authz rules of the contract around every
// operation and loads the records of the path.
type Authorizer struct {
	api     *API
	rules   map[string]AuthzRule
	base    string
	checker authz.Checker
	errors  *prometheus.CounterVec
}

// Authorizer builds the middleware that authorizes the operations of the
// given contract. The base is the path the contract is served below, it is
// removed from the matched route before the rule is looked up.
func (a *API) Authorizer(spec *openapi3.T, base string) (*Authorizer, error) {
	rules, err := AuthzRules(spec)

	if err != nil {
		return nil, err
	}

	auth := &Authorizer{
		api:     a,
		rules:   rules,
		base:    strings.TrimSuffix(base, "/"),
		checker: a.storage.Authz(),
	}

	auth.errors = a.authzErrors

	return auth, nil
}

// Middleware returns the chi middleware that enforces the rules.
func (z *Authorizer) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pattern := ""

		if rctx := chi.RouteContext(r.Context()); rctx != nil {
			pattern = strings.TrimSuffix(rctx.RoutePattern(), "/")
		}

		pattern = strings.TrimPrefix(pattern, z.base)

		if pattern == "" {
			pattern = "/"
		}

		rule, ok := z.rules[OperationKey(r.Method, pattern)]

		if !ok {
			slog.Error(
				"Denied operation without authorization rule",
				slog.String("method", r.Method),
				slog.String("route", pattern),
			)

			z.api.RenderNotify(w, r, Notification{
				Message: ToPtr("Not allowed to access this resource"),
				Status:  ToPtr(http.StatusForbidden),
			})

			return
		}

		if rule.Public {
			next.ServeHTTP(w, r)
			return
		}

		principal := current.GetUser(r.Context())

		if principal == nil {
			z.api.RenderNotify(w, r, Notification{
				Message: ToPtr("Not authenticated"),
				Status:  ToPtr(http.StatusUnauthorized),
			})

			return
		}

		if record := current.GetToken(r.Context()); record != nil && rule.Session {
			z.api.RenderNotify(w, r, Notification{
				Message: ToPtr("Access tokens cannot hand out or manage credentials"),
				Status:  ToPtr(http.StatusForbidden),
			})

			return
		}

		// A token can narrow what its owner may do, never widen it: a token
		// of the scope read only reads.
		if record := current.GetToken(r.Context()); record != nil &&
			record.Scope != model.AccessTokenScopeWrite &&
			r.Method != http.MethodGet &&
			r.Method != http.MethodHead &&
			r.Method != http.MethodOptions {
			z.api.RenderNotify(w, r, Notification{
				Message: ToPtr("The access token may only read"),
				Status:  ToPtr(http.StatusForbidden),
			})

			return
		}

		if rule.Authenticated {
			next.ServeHTTP(w, r)
			return
		}

		checks := rule.Checks()

		// Platform operations first, they do not depend on any record and
		// answer 403 before a path is looked at.
		for _, check := range checks {
			if objectType(check.Object) != platformType {
				continue
			}

			if !z.platform(principal, check) {
				z.api.RenderNotify(w, r, Notification{
					Message: ToPtr("Only admins can access this resource"),
					Status:  ToPtr(http.StatusForbidden),
				})

				return
			}
		}

		ctx, ok := z.api.Resources(w, r)

		if !ok {
			return
		}

		for _, check := range checks {
			kind := objectType(check.Object)

			if kind == platformType {
				continue
			}

			object, ok := resolveObject(r, check.Object)

			if !ok {
				z.api.RenderNotify(w, r, Notification{
					Message: ToPtr("Failed to find " + kind),
					Status:  ToPtr(http.StatusNotFound),
				})

				return
			}

			allowed, err := z.checker.Check(
				ctx,
				"user:"+principal.ID,
				check.Relation,
				object,
			)

			if err != nil {
				slog.Error(
					"Failed to check authorization",
					slog.Any("error", err),
					slog.String("operation", rule.Operation),
					slog.String("relation", check.Relation),
					slog.String("type", kind),
				)

				if z.errors != nil {
					z.errors.WithLabelValues(check.Relation).Inc()
				}

				// Never an implicit allow: the caller tries again.
				z.api.RenderNotify(w, r, Notification{
					Message: ToPtr("Authorization is not available"),
					Status:  ToPtr(http.StatusServiceUnavailable),
				})

				return
			}

			if !allowed {
				z.api.RenderNotify(w, r, Notification{
					Message: ToPtr("Failed to find " + kind),
					Status:  ToPtr(http.StatusNotFound),
				})

				return
			}
		}

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// platform decides a rule on the platform, which only the admin relation has.
func (z *Authorizer) platform(principal *model.User, check AuthzCheck) bool {
	return check.Relation == platformAdmin && principal.Admin
}

// resolveObject replaces the {name} placeholders of an object by the path
// parameters of the request, an empty or missing one fails.
func resolveObject(r *http.Request, object string) (string, bool) {
	var (
		out     strings.Builder
		rest    = object
		missing bool
	)

	for {
		start := strings.Index(rest, "{")

		if start < 0 {
			out.WriteString(rest)
			break
		}

		end := strings.Index(rest[start:], "}")

		if end < 0 {
			return "", false
		}

		value := chi.URLParam(r, rest[start+1:start+end])

		if value == "" {
			missing = true
		}

		out.WriteString(rest[:start])
		out.WriteString(value)
		rest = rest[start+end+1:]
	}

	return out.String(), !missing
}

// Resources loads the records the path of the request names (group_id,
// user_id) into the context for the handlers. It answers 404 for a missing
// record and 500 for a fault, and reports whether the request may go on.
func (a *API) Resources(w http.ResponseWriter, r *http.Request) (context.Context, bool) {
	ctx := r.Context()
	rctx := chi.RouteContext(ctx)

	if rctx == nil {
		return ctx, true
	}

	for _, name := range rctx.URLParams.Keys {
		id := chi.URLParam(r, name)

		switch name {
		case "group_id":
			record, err := a.storage.Groups.Show(ctx, id)

			if !a.loaded(w, r, err, "group", id, store.ErrGroupNotFound) {
				return ctx, false
			}

			ctx = context.WithValue(ctx, groupContext, record)
		case "user_id":
			record, err := a.storage.Users.Show(ctx, id)

			// Service accounts have their own routes, a person's route does
			// not reach them.
			if err == nil && record.Kind == model.UserKindService {
				err = store.ErrUserNotFound
			}

			if !a.loaded(w, r, err, "user", id, store.ErrUserNotFound) {
				return ctx, false
			}

			ctx = context.WithValue(ctx, userContext, record)
		case "service_account_id":
			record, err := a.storage.ServiceAccounts.Show(ctx, id)

			if !a.loaded(w, r, err, "service account", id, store.ErrServiceAccountNotFound) {
				return ctx, false
			}

			ctx = context.WithValue(ctx, serviceAccountContext, record)
		}
	}

	return ctx, true
}

// loaded renders the failure of loading a record and reports whether the
// request may go on.
func (a *API) loaded(w http.ResponseWriter, r *http.Request, err error, kind, id string, missing error) bool {
	if err == nil {
		return true
	}

	if errors.Is(err, missing) {
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to find " + kind),
			Status:  ToPtr(http.StatusNotFound),
		})

		return false
	}

	slog.Error(
		"Failed to load "+kind,
		slog.Any("error", err),
		slog.String("action", "Resources"),
		slog.String(kind, id),
	)

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Failed to load " + kind),
		Status:  ToPtr(http.StatusInternalServerError),
	})

	return false
}
