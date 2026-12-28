package store

import (
	"errors"
)

var (
	// ErrNotProvisioned is returned when a login has no user and creating one is not allowed.
	ErrNotProvisioned = errors.New("the user is not provisioned")

	// ErrAlreadyAssigned defines the error if relation is already assigned.
	ErrAlreadyAssigned = errors.New("user pack already exists")

	// ErrNotAssigned defines the error if relation is not assigned.
	ErrNotAssigned = errors.New("user pack is not defined")

	// ErrGroupNotFound is returned when a user was not found.
	ErrGroupNotFound = errors.New("group not found")

	// ErrUserNotFound is returned when a user was not found.
	ErrUserNotFound = errors.New("user not found")

	// ErrInvalidAccessToken is returned for an access token that is unknown,
	// expired, revoked or owned by someone who may not sign in, the reason
	// is never told to the caller.
	ErrInvalidAccessToken = errors.New("invalid access token")

	// ErrServiceAccountNotFound is returned when a service account was not found.
	ErrServiceAccountNotFound = errors.New("service account not found")

	// ErrTokenNotFound is returned when a token was not found.
	ErrTokenNotFound = errors.New("token not found")
)
