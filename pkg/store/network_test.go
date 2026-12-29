//go:build database

package store

import (
	"os"
	"strings"
	"testing"

	"github.com/gopad/gopad-api/pkg/config"
)

// networkDatabase reads the database of a throwaway container from the
// settings that `mise run test:container up postgres` or `up mariadb` prints.
// Without an address the networked tests are skipped.
func networkDatabase(t *testing.T) config.Database {
	t.Helper()

	address := os.Getenv("GOPAD_API_DATABASE_ADDRESS")

	if address == "" {
		t.Skip("GOPAD_API_DATABASE_ADDRESS is not set, no database container to test against")
	}

	options := map[string]string{}

	for _, pair := range strings.Split(os.Getenv("GOPAD_API_DATABASE_OPTIONS"), ",") {
		if key, value, ok := strings.Cut(pair, "="); ok {
			options[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}

	return config.Database{
		Driver:   os.Getenv("GOPAD_API_DATABASE_DRIVER"),
		Address:  address,
		Port:     os.Getenv("GOPAD_API_DATABASE_PORT"),
		Username: os.Getenv("GOPAD_API_DATABASE_USERNAME"),
		Password: os.Getenv("GOPAD_API_DATABASE_PASSWORD"),
		Name:     os.Getenv("GOPAD_API_DATABASE_NAME"),
		Options:  options,
	}
}

func TestMigrationsRoundTripOnTheNetworkedDatabase(t *testing.T) {
	migrationsRoundTrip(t, networkDatabase(t))
}
