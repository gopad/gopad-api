package store

import (
	"context"
	"errors"
	"testing"

	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestWorkspaceMakesItsCreatorTheOwnerAndDropsTheTuplesWithIt(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")
	view := storage.WithPrincipal(owner)

	workspace := &model.Workspace{Name: "Team Notes"}
	require.NoError(t, view.Workspaces.Create(ctx, workspace))
	require.Len(t, workspace.ID, 26)
	require.Equal(t, "team-notes", workspace.Slug)

	document := &model.Document{Title: "Ideas"}
	require.NoError(t, view.Documents.Create(ctx, workspace, document))

	allowed, err := view.Workspaces.AllowedIDs(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{workspace.ID}, allowed)

	records, total, err := view.Workspaces.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, records, 1)

	// A document is only found in its own workspace, by id or slug.
	other := &model.Workspace{Name: "Other Space"}
	require.NoError(t, view.Workspaces.Create(ctx, other))

	_, err = view.Documents.Show(ctx, other, document.ID)
	require.ErrorIs(t, err, ErrDocumentNotFound)

	found, err := view.Documents.Show(ctx, workspace, "ideas")
	require.NoError(t, err)
	require.Equal(t, document.ID, found.ID)

	require.NoError(t, view.Workspaces.Delete(ctx, workspace.Slug))

	_, err = view.Workspaces.Show(ctx, workspace.ID)
	require.ErrorIs(t, err, ErrWorkspaceNotFound)

	for _, object := range []string{"workspace:" + workspace.ID, "document:" + document.ID} {
		tuples, err := storage.Authz().Read(ctx, object)
		require.NoError(t, err)
		require.Empty(t, tuples, object)
	}
}

func TestListingWorkspacesIsUndecidableWhenTheBackendFails(t *testing.T) {
	storage := newDemoStore(t)
	owner := newOwner(t, storage, "alice")

	checker := authz.NewMockChecker(gomock.NewController(t))
	checker.EXPECT().ListObjects(gomock.Any(), "user:"+owner.ID, "user", "workspace").Return(nil, errors.New("down"))

	view := storage.WithPrincipal(owner)
	view.authz = checker

	_, _, err := view.Workspaces.List(context.Background(), model.ListParams{})
	require.ErrorIs(t, err, authz.ErrUndecidable)
}
