package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gopad/gopad-api/pkg/model"
)

const (
	// DemoPassword is the password assigned to every demo user.
	DemoPassword = "p455w0rd"
)

var (
	// ErrDemoExists is returned if the demo data has already been bootstrapped.
	ErrDemoExists = errors.New("demo data already exists")
)

type demoUser struct {
	username string
	fullname string
	email    string
	admin    bool
	active   bool
}

type demoGroup struct {
	name  string
	users map[string]string
}

var (
	demoUsers = []demoUser{
		{"alice", "Alice Anderson", "alice@example.com", true, true},
		{"bob", "Bob Brown", "bob@example.com", false, true},
		{"carol", "Carol Clark", "carol@example.com", false, true},
		{"dave", "Dave Davis", "dave@example.com", false, false},
	}

	demoGroups = []demoGroup{
		{"Operators", map[string]string{"alice": "admin", "bob": "user"}},
		{"Developers", map[string]string{"bob": "admin", "carol": "user"}},
		{"Auditors", map[string]string{"dave": "user"}},
	}
)

// Demo bootstraps the database with demo data covering all entities: users and groups.
// Everything is created through the regular store methods on behalf of the
// given admin, so authorization tuples are written as well. It is a no-op
// returning ErrDemoExists if the demo groups are already present.
func (s *Store) Demo(ctx context.Context, admin *model.User) error {
	previous := s.principal
	s.principal = admin

	defer func() { s.principal = previous }()

	if _, err := s.Groups.Show(ctx, strings.ToLower(demoGroups[0].name)); err == nil {
		return ErrDemoExists
	} else if !errors.Is(err, ErrGroupNotFound) {
		return err
	}

	users, err := s.demoUsers(ctx)

	if err != nil {
		return fmt.Errorf("failed to create demo users: %w", err)
	}

	if err := s.demoGroups(ctx, users); err != nil {
		return fmt.Errorf("failed to create demo groups: %w", err)
	}

	return nil
}

func (s *Store) demoUsers(ctx context.Context) (map[string]*model.User, error) {
	result := make(map[string]*model.User, len(demoUsers))

	for _, row := range demoUsers {
		record, err := s.Users.Show(ctx, row.username)

		if err == nil {
			result[row.username] = record

			continue
		}

		if !errors.Is(err, ErrUserNotFound) {
			return nil, err
		}

		record = &model.User{
			Username: row.username,
			Password: DemoPassword,
			Email:    row.email,
			Fullname: row.fullname,
			Admin:    row.admin,
			Active:   row.active,
		}

		if err := s.Users.Create(ctx, record); err != nil {
			return nil, err
		}

		result[row.username] = record
	}

	return result, nil
}

func (s *Store) demoGroups(ctx context.Context, users map[string]*model.User) error {
	for _, row := range demoGroups {
		record, err := s.Groups.Show(ctx, strings.ToLower(row.name))

		if errors.Is(err, ErrGroupNotFound) {
			record = &model.Group{Name: row.name}
			err = s.Groups.Create(ctx, record)
		}

		if err != nil {
			return err
		}

		for username, perm := range row.users {
			if err := s.Groups.AttachUser(ctx, model.UserGroupParams{
				UserID:  users[username].ID,
				GroupID: record.ID,
				Perm:    perm,
			}); err != nil && !errors.Is(err, ErrAlreadyAssigned) {
				return err
			}
		}
	}

	return nil
}
