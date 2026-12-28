package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"text/tabwriter"
	"time"

	"github.com/gopad/gopad-api/pkg/command/common"
	"github.com/gopad/gopad-api/pkg/command/flags"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/gopad/gopad-api/pkg/store"
	"github.com/spf13/cobra"
)

var (
	tokenCmd = &cobra.Command{
		Use:   "token",
		Short: "Manage access tokens without the web interface",
		Long: `Create, list and revoke access tokens straight in the database, for
scripts, Terraform or Ansible that have to start headless. The commands work
while the server runs and use the same service layer as the API. The token
printed by "token create" is the only thing written to stdout, everything else
goes to stderr.`,
		Args: cobra.NoArgs,

		// The logs of a token command go to stderr, so that stdout holds
		// nothing but what a script asked for.
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			logOut = os.Stderr

			return setupLogger()
		},
	}

	tokenCreateCmd = &cobra.Command{
		Use:   "create",
		Short: "Create an access token and print it",
		Long: `Create an access token for a user and print only the token to stdout. The
token is shown once and cannot be read again. The user defaults to the bootstrap
admin of admin.username.`,
		Run:  tokenCreateAction,
		Args: cobra.NoArgs,
	}

	tokenListCmd = &cobra.Command{
		Use:   "list",
		Short: "List the access tokens of a user",
		Run:   tokenListAction,
		Args:  cobra.NoArgs,
	}

	tokenRevokeCmd = &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke an access token of a user",
		Run:   tokenRevokeAction,
		Args:  cobra.ExactArgs(1),
	}

	tokenUser    string
	tokenName    string
	tokenScope   string
	tokenExpires time.Duration
)

func init() {
	rootCmd.AddCommand(tokenCmd)

	tokenCmd.AddCommand(tokenCreateCmd)
	tokenCmd.AddCommand(tokenListCmd)
	tokenCmd.AddCommand(tokenRevokeCmd)

	flags.Database(tokenCmd, config.Defaults())

	tokenCmd.PersistentFlags().StringVar(
		&tokenUser,
		"user",
		"",
		"Username or id of the owner, the bootstrap admin by default",
	)

	tokenCreateCmd.Flags().StringVar(
		&tokenName,
		"name",
		"cli",
		"Name of the token",
	)

	tokenCreateCmd.Flags().StringVar(
		&tokenScope,
		"scope",
		model.AccessTokenScopeWrite,
		"Scope of the token, read or write",
	)

	tokenCreateCmd.Flags().DurationVar(
		&tokenExpires,
		"expires",
		0,
		"Lifetime of the token, capped by auth.token.max_lifetime which is also the default",
	)
}

func tokenCreateAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	secret, err := createAccessToken(ccmd.Context(), storage, cfg, tokenUser, tokenName, tokenScope, tokenExpires)

	if err != nil {
		common.Fail(err, "Failed to create access token")
	}

	_, _ = fmt.Fprintln(ccmd.OutOrStdout(), secret)
}

func tokenListAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	if err := listAccessTokens(ccmd.Context(), storage, cfg, tokenUser, ccmd.OutOrStdout()); err != nil {
		common.Fail(err, "Failed to list access tokens")
	}
}

func tokenRevokeAction(ccmd *cobra.Command, args []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	if err := revokeAccessToken(ccmd.Context(), storage, cfg, tokenUser, args[0]); err != nil {
		common.Fail(err, "Failed to revoke access token")
	}
}

// tokenOwner finds the owner of the tokens, the bootstrap admin by default.
func tokenOwner(ctx context.Context, storage *store.Store, conf *config.Config, name string) (*model.User, error) {
	if name == "" {
		name = conf.Admin.Username
	}

	if name == "" {
		return nil, errors.New("no user given and admin.username is empty")
	}

	owner, err := storage.Users.Show(ctx, name)

	if err != nil {
		return nil, fmt.Errorf("failed to find user %q: %w", name, err)
	}

	return owner, nil
}

// createAccessToken creates a token for the owner and returns its secret. The
// secret is never logged.
func createAccessToken(ctx context.Context, storage *store.Store, conf *config.Config, user, name, scope string, expires time.Duration) (string, error) {
	owner, err := tokenOwner(ctx, storage, conf, user)

	if err != nil {
		return "", err
	}

	params := store.CreateToken{
		Owner:       owner,
		CreatedBy:   owner.ID,
		Name:        name,
		Scope:       scope,
		MaxLifetime: conf.Auth.Token.MaxLifetime,
	}

	if expires > 0 {
		if limit := conf.Auth.Token.MaxLifetime; limit > 0 && expires > limit {
			slog.Warn(
				"Lifetime capped by auth.token.max_lifetime",
				slog.Duration("requested", expires),
				slog.Duration("max_lifetime", limit),
			)

			expires = limit
		}

		params.ExpiresAt = time.Now().Add(expires)
	}

	record, secret, err := storage.Tokens.Create(ctx, params)

	if err != nil {
		return "", err
	}

	slog.Info(
		"Created access token",
		slog.String("token", record.ID),
		slog.String("owner", owner.Username),
		slog.String("scope", record.Scope),
		slog.Time("expires_at", record.ExpiresAt),
	)

	return secret, nil
}

// listAccessTokens prints the tokens of the owner, never a secret.
func listAccessTokens(ctx context.Context, storage *store.Store, conf *config.Config, user string, out io.Writer) error {
	owner, err := tokenOwner(ctx, storage, conf, user)

	if err != nil {
		return err
	}

	records, _, err := storage.Tokens.List(ctx, owner.ID, model.ListParams{})

	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tNAME\tSCOPE\tPREFIX\tEXPIRES")

	for _, record := range records {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", record.ID, record.Name, record.Scope, record.Prefix, record.ExpiresAt.Format(time.RFC3339))
	}

	return w.Flush()
}

// revokeAccessToken ends a token of the owner at once.
func revokeAccessToken(ctx context.Context, storage *store.Store, conf *config.Config, user, id string) error {
	owner, err := tokenOwner(ctx, storage, conf, user)

	if err != nil {
		return err
	}

	return storage.Tokens.Revoke(ctx, owner.ID, id)
}
