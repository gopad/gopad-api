package v1

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/go-chi/render"
	"github.com/gopad/gopad-api/pkg/authn"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/metrics"
	"github.com/gopad/gopad-api/pkg/middleware/current"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/queue"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/gopad/gopad-api/pkg/token"
	"github.com/gopad/gopad-api/pkg/upload"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

//go:generate oapi-codegen --config=config.yaml ../../../openapi/v1.yaml

var (
	_ ServerInterface = (*API)(nil)

	// ErrUnsupportedImageFormat defines the error for unsupported image formats.
	ErrUnsupportedImageFormat = fmt.Errorf("unsupported avatar file format")
)

func init() {
	openapi3filter.RegisterBodyDecoder("image/jpeg", openapi3filter.FileBodyDecoder)
	openapi3filter.RegisterBodyDecoder("image/png", openapi3filter.FileBodyDecoder)
}

// New creates a new API that adds the handler implementations.
func New(
	cfg *config.Config,
	registry *metrics.Metrics,
	identity *authn.Authenticator,
	issuers []authn.Issuer,
	uploads upload.Upload,
	storage *store.Store,
	broker queue.Broker,
) *API {
	api := &API{
		config:   cfg,
		registry: registry,
		identity: identity,
		issuers:  issuers,
		admins:   authn.AdminsFrom(cfg),
		linked:   authn.NewCache[*model.User](5*time.Second, time.Now),
		uploads:  uploads,
		storage:  storage,
		broker:   broker,
	}

	if registry != nil {
		api.authzErrors = registry.RegisterCounter(prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: registry.Namespace,
			Name:      "authz_check_errors_total",
			Help:      "Total number of authorization checks that could not be decided, by relation.",
		}, []string{"relation"}))
	}

	return api
}

// API provides the http.Handler for the OpenAPI implementation.
type API struct {
	config   *config.Config
	registry *metrics.Metrics
	identity *authn.Authenticator
	issuers  []authn.Issuer
	admins   authn.Admins
	linked   *authn.Cache[*model.User]
	uploads  upload.Upload
	storage  *store.Store
	broker   queue.Broker

	authzErrors *prometheus.CounterVec
}

// RenderNotify is a helper to set a correct status for notifications.
func (a *API) RenderNotify(w http.ResponseWriter, r *http.Request, notify Notification) {
	render.Status(
		r,
		FromPtr(notify.Status),
	)

	render.JSON(
		w,
		r,
		notify,
	)
}

// Authentication provides the authentication for the OpenAPI filter. Both
// schemes carry either an access token (gpt_...) or a token of an issuer.
func (a *API) Authentication(ctx context.Context, input *openapi3filter.AuthenticationInput) error {
	scheme := input.SecuritySchemeName
	operation := input.RequestValidationInput.Route.Operation.OperationID

	logger := slog.With(
		slog.String("scheme", scheme),
		slog.String("operation", operation),
	)

	var credential string

	switch scheme {
	case "Header":
		credential = strings.TrimSpace(
			input.RequestValidationInput.Request.Header.Get(
				input.SecurityScheme.Name,
			),
		)

		if credential == "" {
			return fmt.Errorf("missing authorization header")
		}

	case "Bearer":
		credential = bearerToken(input.RequestValidationInput.Request)

		if credential == "" {
			return fmt.Errorf("missing authorization bearer")
		}

	default:
		return fmt.Errorf("unknown security scheme: %s", scheme)
	}

	if token.IsAccess(credential) {
		return a.authenticateAccessToken(ctx, input, credential)
	}

	user, err := a.authenticateIssuer(ctx, credential)

	if err != nil {
		logger.Debug(
			"Failed to authenticate token of an issuer",
			slog.Any("error", err),
		)

		return fmt.Errorf("invalid token")
	}

	if !user.Active {
		return fmt.Errorf("the user is not active")
	}

	if user.Kind == model.UserKindService {
		return fmt.Errorf("service accounts authenticate with access tokens only")
	}

	logger.Debug(
		"Authenticated",
		slog.String("user", user.Username),
	)

	current.SetUser(
		input.RequestValidationInput.Request.Context(),
		user,
	)

	return nil
}

// bearerToken returns the text of an Authorization: Bearer header.
func bearerToken(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))

	if len(header) < len("Bearer ") || !strings.EqualFold(header[:len("Bearer")], "Bearer") {
		return ""
	}

	return strings.TrimSpace(header[len("Bearer"):])
}

// authenticateIssuer verifies a token of an identity provider and returns the
// user it belongs to, created at the first login if the provisioning allows
// it. The result is remembered for a few seconds.
func (a *API) authenticateIssuer(ctx context.Context, raw string) (*model.User, error) {
	if a.identity == nil {
		return nil, fmt.Errorf("no identity provider is configured")
	}

	claims, err := a.identity.Verify(ctx, raw)

	if err != nil {
		return nil, err
	}

	key := claims.Issuer + "\x00" + claims.Subject

	if user, ok := a.linked.Get(key); ok {
		return user, nil
	}

	user, err := a.storage.Auth.Link(
		ctx,
		store.Identity{
			Issuer:        claims.Issuer,
			Subject:       claims.Subject,
			Username:      claims.Username,
			Email:         claims.Email,
			Fullname:      claims.Name,
			EmailVerified: claims.EmailVerified,
			Admin:         a.admins.Match(claims),
		},
		a.config.Auth.LinkOrder(),
		a.config.Auth.Provision,
	)

	if err != nil {
		return nil, err
	}

	a.linked.Set(key, user, time.Time{})

	return user, nil
}

// authenticateAccessToken authenticates a request with an access token. The
// request acts as the owner of the token, and neither the token nor the reason
// of a refusal ever reaches a log, a trace or the answer: the token id is the
// key to follow a token by.
func (a *API) authenticateAccessToken(ctx context.Context, input *openapi3filter.AuthenticationInput, raw string) error {
	request := input.RequestValidationInput.Request

	record, owner, err := a.storage.Tokens.Authenticate(ctx, raw)

	if err != nil {
		if !errors.Is(err, store.ErrInvalidAccessToken) {
			slog.Error(
				"Failed to authenticate access token",
				slog.Any("error", err),
				slog.String("operation", input.RequestValidationInput.Route.Operation.OperationID),
			)
		}

		return fmt.Errorf("invalid access token")
	}

	trace.SpanFromContext(request.Context()).SetAttributes(
		attribute.String("auth.token_id", record.ID),
		attribute.String("enduser.id", owner.ID),
	)

	slog.Debug(
		"Authenticated by access token",
		slog.String("token", record.ID),
		slog.String("operation", input.RequestValidationInput.Route.Operation.OperationID),
	)

	current.SetUser(request.Context(), owner)
	current.SetToken(request.Context(), record)

	return nil
}
