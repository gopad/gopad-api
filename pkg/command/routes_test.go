package command

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	v1 "github.com/gopad/gopad-api/pkg/api/v1"
	"github.com/stretchr/testify/require"
)

func TestPrintRoutesTable(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, printRoutes(&out, "table"))

	text := out.String()
	require.Contains(t, text, "METHOD")
	require.Regexp(t, `GET\s+/auth/providers\s+ListProviders\s+public`, text)
	require.Regexp(t, `GET\s+/groups\s+ListGroups\s+authenticated \(list group\)`, text)
	require.Regexp(t, `DELETE\s+/groups/\{group_id\}\s+DeleteGroup\s+admin platform:gopad`, text)
}

func TestPrintRoutesJSON(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, printRoutes(&out, "json"))

	var rows []route
	require.NoError(t, json.Unmarshal(out.Bytes(), &rows))

	spec, err := v1.GetSpec()
	require.NoError(t, err)

	count := 0

	for _, item := range spec.Paths.Map() {
		count += len(item.Operations())
	}

	require.Len(t, rows, count)

	for i := 1; i < len(rows); i++ {
		require.LessOrEqual(t, rows[i-1].Path, rows[i].Path, "rows are sorted by path")
	}
}

func TestPrintRoutesUnknownFormat(t *testing.T) {
	err := printRoutes(&bytes.Buffer{}, "yaml")

	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "unknown format"))
}
