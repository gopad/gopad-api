package command

import (
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/getkin/kin-openapi/openapi3"
	v1 "github.com/gopad/gopad-api/pkg/api/v1"
	"github.com/gopad/gopad-api/pkg/command/common"
	"github.com/spf13/cobra"
)

const (
	routesFormatTable = "table"
	routesFormatJSON  = "json"
)

var (
	routesCmd = &cobra.Command{
		Use:   "routes",
		Short: "Print the available routes",
		Long: `Print every route of the API with its operation and what it needs to be
called: public, authenticated or the relation and object of its x-authz rule.
The table is built from the OpenAPI contract the server routes from, so it is
exactly what the server serves.`,
		Run:  routesAction,
		Args: cobra.NoArgs,
	}

	routesFormat string
)

// route is one row of the printed route table.
type route struct {
	Method         string `json:"method"`
	Path           string `json:"path"`
	OperationID    string `json:"operation_id"`
	Authentication string `json:"authentication"`
}

func init() {
	rootCmd.AddCommand(routesCmd)

	routesCmd.Flags().StringVar(
		&routesFormat,
		"format",
		routesFormatTable,
		"Output format, table or json",
	)
}

func routesAction(ccmd *cobra.Command, _ []string) {
	if err := printRoutes(ccmd.OutOrStdout(), routesFormat); err != nil {
		common.Fail(err, "Failed to print the routes")
	}
}

// routeTable builds the sorted route table from a contract.
func routeTable(spec *openapi3.T) ([]route, error) {
	rules, err := v1.AuthzRules(spec)

	if err != nil {
		return nil, err
	}

	keys := v1.SortedKeys(rules)
	table := make([]route, 0, len(keys))

	for _, key := range keys {
		var method, path string

		if _, err := fmt.Sscanf(key, "%s %s", &method, &path); err != nil {
			return nil, fmt.Errorf("failed to read operation key %q: %w", key, err)
		}

		rule := rules[key]

		table = append(table, route{
			Method:         method,
			Path:           path,
			OperationID:    rule.Operation,
			Authentication: rule.Describe(),
		})
	}

	return table, nil
}

// printRoutes writes the routes of the API contract in the given format.
func printRoutes(w io.Writer, format string) error {
	spec, err := v1.GetSpec()

	if err != nil {
		return fmt.Errorf("failed to load the openapi spec: %w", err)
	}

	table, err := routeTable(spec)

	if err != nil {
		return err
	}

	switch format {
	case routesFormatJSON:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")

		return enc.Encode(table)
	case routesFormatTable:
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

		_, _ = fmt.Fprintln(tw, "METHOD\tPATH\tOPERATION\tAUTHENTICATION")

		for _, row := range table {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", row.Method, row.Path, row.OperationID, row.Authentication)
		}

		return tw.Flush()
	}

	return fmt.Errorf("unknown format %q, use table or json", format)
}
