package model

import (
	"strings"

	"github.com/dchest/uniuri"
)

// NewID generates the identifier for a new record: 20 lowercase characters,
// safe to use in URLs and authorization objects.
func NewID() string {
	return strings.ToLower(uniuri.NewLen(uniuri.UUIDLen))
}
