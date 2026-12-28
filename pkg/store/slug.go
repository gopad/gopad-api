package store

import (
	"context"
	"fmt"

	"github.com/Machiel/slugify"
	"github.com/dchest/uniuri"
)

// uniqueSlug makes a slug of the value that taken does not report as used,
// with a random suffix when the plain one is taken.
func uniqueSlug(ctx context.Context, value string, taken func(ctx context.Context, slug string) (bool, error)) (string, error) {
	slug := slugify.Slugify(value)

	for range 10 {
		used, err := taken(ctx, slug)

		if err != nil {
			return "", err
		}

		if !used {
			return slug, nil
		}

		slug = slugify.Slugify(fmt.Sprintf("%s-%s", value, uniuri.NewLen(6)))
	}

	return "", fmt.Errorf("no free slug for %q", value)
}
