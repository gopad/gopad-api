package v1

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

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
	identity *authn.Authn,
	uploads upload.Upload,
	storage *store.Store,
	broker queue.Broker,
) *API {
	api := &API{
		config:   cfg,
		registry: registry,
		identity: identity,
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
	identity *authn.Authn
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

// Authentication provides the authentication for the OpenAPI filter.
func (a *API) Authentication(ctx context.Context, input *openapi3filter.AuthenticationInput) error {
	authenticating := &model.User{}
	scheme := input.SecuritySchemeName
	operation := input.RequestValidationInput.Route.Operation.OperationID

	logger := slog.With(
		slog.String("scheme", scheme),
		slog.String("operation", operation),
	)

	switch scheme {
	case "Header":
		header := input.RequestValidationInput.Request.Header.Get(
			input.SecurityScheme.Name,
		)

		if header == "" {
			return fmt.Errorf("missing authorization header")
		}

		if token.IsAccess(strings.TrimSpace(header)) {
			return a.authenticateAccessToken(ctx, input, strings.TrimSpace(header))
		}

		t, err := token.Verify(
			a.config.Auth.Session.Secret,
			strings.TrimSpace(
				header,
			),
		)

		if err != nil {
			return fmt.Errorf("failed to parse auth token")
		}

		user, err := a.storage.Auth.ByID(
			ctx,
			t.Ident,
		)

		if err != nil {
			logger.Error(
				"Failed to find user",
				slog.Any("error", err),
				slog.String("user", t.Ident),
			)

			return fmt.Errorf("failed to find user")
		}

		logger.Debug(
			"Authentication",
			slog.String("user", t.Login),
		)

		authenticating = user

	case "Bearer":
		header := input.RequestValidationInput.Request.Header.Get(
			"Authorization",
		)

		if header == "" {
			return fmt.Errorf("missing authorization bearer")
		}

		if raw := strings.TrimSpace(strings.TrimPrefix(header, "Bearer")); token.IsAccess(raw) {
			return a.authenticateAccessToken(ctx, input, raw)
		}

		t, err := token.Verify(
			a.config.Auth.Session.Secret,
			strings.TrimSpace(
				strings.Replace(
					header,
					"Bearer",
					"",
					1,
				),
			),
		)

		if err != nil {
			return fmt.Errorf("failed to parse auth token")
		}

		user, err := a.storage.Auth.ByID(
			ctx,
			t.Ident,
		)

		if err != nil {
			logger.Error(
				"Failed to find user",
				slog.Any("error", err),
				slog.String("user", t.Ident),
			)

			return fmt.Errorf("failed to find user")
		}

		logger.Debug(
			"Authentication",
			slog.String("user", t.Login),
		)

		authenticating = user

	case "Basic":
		username, password, ok := input.RequestValidationInput.Request.BasicAuth()

		if !ok {
			return fmt.Errorf("missing credentials")
		}

		user, err := a.storage.Auth.ByCreds(
			ctx,
			username,
			password,
		)

		if err != nil {
			logger.Error(
				"Wrong credentials",
				slog.Any("error", err),
				slog.String("user", username),
			)

			return fmt.Errorf("wrong credentials")
		}

		logger.Debug(
			"Authentication",
			slog.String("user", username),
		)

		authenticating = user

	default:
		return fmt.Errorf("unknown security scheme: %s", scheme)
	}

	slog.Debug(
		"Authenticated",
		slog.String("username", authenticating.Username),
		slog.String("operation", operation),
	)

	current.SetUser(
		input.RequestValidationInput.Request.Context(),
		authenticating,
	)

	return nil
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
