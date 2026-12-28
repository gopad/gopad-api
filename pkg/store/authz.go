package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/gopad/gopad-api/pkg/authz"
)

// authzUserSubject builds the subject of a user for the relationship tuples.
func authzUserSubject(id string) string {
	return "user:" + id
}

// parseID extracts the id portion of an object or subject reference
// ("kind:id" or "kind:id#relation").
func parseID(ref string) string {
	id := ref

	if i := strings.IndexByte(id, ':'); i != -1 {
		id = id[i+1:]
	}

	if i := strings.IndexByte(id, '#'); i != -1 {
		id = id[:i]
	}

	return id
}

// undecidable marks the failure of the authorization backend, a request that
// depends on it is answered with 503 and never as if the answer was no.
func undecidable(err error) error {
	return fmt.Errorf("%w: %w", authz.ErrUndecidable, err)
}

// dropTuples removes every direct tuple of the objects, a record that is gone
// must not leave grants behind that a later record with the same id could use.
func dropTuples(ctx context.Context, checker authz.Checker, objects ...string) error {
	for _, object := range objects {
		tuples, err := checker.Read(ctx, object)

		if err != nil {
			return err
		}

		if len(tuples) == 0 {
			continue
		}

		if err := checker.Delete(ctx, tuples...); err != nil {
			return err
		}
	}

	return nil
}
