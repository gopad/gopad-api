package store

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPostgresDSN(t *testing.T) {
	meta := url.Values{"sslmode": []string{"disable"}}

	require.Equal(t,
		"postgres://gopad:gopad@postgres:5432/gopad?sslmode=disable",
		postgresDSN("gopad", "gopad", "postgres", "5432", "gopad", meta),
	)

	require.Equal(t,
		"postgres://gopad@db.example.com:5433/gopad?sslmode=disable",
		postgresDSN("gopad", "", "db.example.com", "5433", "gopad", meta),
		"no password",
	)

	require.Equal(t,
		"postgres://us%2Fer:p%40ss%3Aword%2F@postgres:5432/gopad?sslmode=disable",
		postgresDSN("us/er", "p@ss:word/", "postgres", "5432", "gopad", meta),
		"special characters of credentials are escaped",
	)

	require.Equal(t,
		"postgres://gopad:gopad@[::1]:5432/gopad?sslmode=disable",
		postgresDSN("gopad", "gopad", "::1", "5432", "gopad", meta),
		"IPv6 hosts",
	)
}
