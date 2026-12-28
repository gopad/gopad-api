package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gopad/gopad-api/pkg/authz"
	"github.com/gopad/gopad-api/pkg/model"
	"github.com/stretchr/testify/require"
)

func (e *tokenEnv) stranger() string {
	e.t.Helper()

	user := &model.User{Username: "stranger1", Email: "s@example.com", Active: true}
	require.NoError(e.t, e.storage.Users.Create(context.Background(), user))

	_, secret := e.mint(user, "")

	return secret
}

func decode[T any](t *testing.T, body []byte) T {
	t.Helper()

	var out T

	require.NoError(t, json.Unmarshal(body, &out))

	return out
}

func TestWorkspacesAreScopedByTheRelationOfTheCaller(t *testing.T) {
	env := newTokenEnv(t)
	_, owner := env.mint(env.member, "")
	stranger := env.stranger()
	adminToken := env.session(env.admin)

	// Anybody signed in may create one and becomes its owner.
	res := env.do(owner, http.MethodPost, "/workspaces", map[string]any{"name": "Team Notes"})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())

	workspace := decode[Workspace](t, res.Body.Bytes())
	require.Equal(t, "team-notes", *workspace.Slug)
	require.Len(t, *workspace.ID, 26)

	tuples, err := env.storage.Authz().Read(context.Background(), "workspace:"+*workspace.ID)
	require.NoError(t, err)
	require.Len(t, tuples, 1)
	require.Equal(t, "owner", tuples[0].Relation)
	require.Equal(t, "user:"+env.member.ID, tuples[0].Subject)

	// The owner reaches it by id and by slug.
	require.Equal(t, http.StatusOK, env.do(owner, http.MethodGet, "/workspaces/"+*workspace.ID, nil).Code)
	require.Equal(t, http.StatusOK, env.do(owner, http.MethodGet, "/workspaces/team-notes", nil).Code)

	// Somebody without a relation does not learn that it exists.
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, "/workspaces/team-notes"},
		{http.MethodPut, "/workspaces/team-notes"},
		{http.MethodDelete, "/workspaces/team-notes"},
		{http.MethodGet, "/workspaces/" + *workspace.ID + "/documents"},
		{http.MethodPost, "/workspaces/team-notes/documents"},
	} {
		require.Equal(t, http.StatusNotFound, env.do(stranger, call.method, call.path, map[string]any{"title": "x"}).Code, call.method+" "+call.path)
	}

	require.Equal(t, http.StatusNotFound, env.do(owner, http.MethodGet, "/workspaces/ghost", nil).Code)

	// Lists only hold what the caller may read, admins see everything.
	list := decode[WorkspacesResponse](t, env.do(owner, http.MethodGet, "/workspaces", nil).Body.Bytes())
	require.Equal(t, int64(1), list.Total)

	list = decode[WorkspacesResponse](t, env.do(stranger, http.MethodGet, "/workspaces", nil).Body.Bytes())
	require.Equal(t, int64(0), list.Total)
	require.Empty(t, list.Workspaces)

	list = decode[WorkspacesResponse](t, env.do(adminToken, http.MethodGet, "/workspaces", nil).Body.Bytes())
	require.Equal(t, int64(1), list.Total)

	// A reader may look but not change anything.
	require.NoError(t, env.storage.Authz().Write(context.Background(), authz.TupleKey{
		Object: "workspace:" + *workspace.ID, Relation: "user", Subject: "user:" + *decode[Profile](t, env.do(stranger, http.MethodGet, "/profile/self", nil).Body.Bytes()).ID,
	}))

	require.Equal(t, http.StatusOK, env.do(stranger, http.MethodGet, "/workspaces/team-notes", nil).Code)
	require.Equal(t, http.StatusNotFound, env.do(stranger, http.MethodPut, "/workspaces/team-notes", map[string]any{"name": "Taken Over"}).Code)

	// Validation answers 422 and the slug stays unique.
	require.Equal(t, http.StatusUnprocessableEntity, env.do(owner, http.MethodPost, "/workspaces", map[string]any{"name": "x"}).Code)

	res = env.do(owner, http.MethodPost, "/workspaces", map[string]any{"name": "Team Notes"})
	require.Equal(t, http.StatusOK, res.Code)
	require.NotEqual(t, "team-notes", *decode[Workspace](t, res.Body.Bytes()).Slug)

	res = env.do(owner, http.MethodPut, "/workspaces/team-notes", map[string]any{"name": "Team Wiki"})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Equal(t, "Team Wiki", *decode[Workspace](t, res.Body.Bytes()).Name)
}

func TestListingWorkspacesAnswersUnavailableWhenTheBackendFails(t *testing.T) {
	env := newTokenEnv(t)
	_, owner := env.mint(env.member, "")

	require.Equal(t, http.StatusOK, env.do(owner, http.MethodPost, "/workspaces", map[string]any{"name": "Team Notes"}).Code)

	env.checker.listFails = true

	// Never an empty list as if there was nothing to see.
	require.Equal(t, http.StatusServiceUnavailable, env.do(owner, http.MethodGet, "/workspaces", nil).Code)

	// Admins are not scoped, so the backend is not asked.
	require.Equal(t, http.StatusOK, env.do(env.session(env.admin), http.MethodGet, "/workspaces", nil).Code)
}

func TestDocumentsLiveInsideTheirWorkspace(t *testing.T) {
	env := newTokenEnv(t)
	_, owner := env.mint(env.member, "")
	stranger := env.stranger()

	var first, second Workspace

	first = decode[Workspace](t, env.do(owner, http.MethodPost, "/workspaces", map[string]any{"name": "First Space"}).Body.Bytes())
	second = decode[Workspace](t, env.do(owner, http.MethodPost, "/workspaces", map[string]any{"name": "Second Space"}).Body.Bytes())

	res := env.do(owner, http.MethodPost, "/workspaces/first-space/documents", map[string]any{"title": "Ideas", "content": "# Ideas"})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())

	document := decode[Document](t, res.Body.Bytes())
	require.Equal(t, "ideas", *document.Slug)
	require.Equal(t, *first.ID, *document.WorkspaceID)

	// The workspace is the parent for the authorization.
	tuples, err := env.storage.Authz().Read(context.Background(), "document:"+*document.ID)
	require.NoError(t, err)
	require.Len(t, tuples, 1)
	require.Equal(t, "parent", tuples[0].Relation)
	require.Equal(t, "workspace:"+*first.ID, tuples[0].Subject)

	// By id and by slug, inside its own workspace only.
	require.Equal(t, http.StatusOK, env.do(owner, http.MethodGet, "/workspaces/first-space/documents/"+*document.ID, nil).Code)
	require.Equal(t, http.StatusOK, env.do(owner, http.MethodGet, "/workspaces/"+*first.ID+"/documents/ideas", nil).Code)
	require.Equal(t, http.StatusNotFound, env.do(owner, http.MethodGet, "/workspaces/second-space/documents/ideas", nil).Code)
	require.Equal(t, http.StatusNotFound, env.do(owner, http.MethodPut, "/workspaces/"+*second.ID+"/documents/"+*document.ID, map[string]any{"title": "Moved"}).Code)
	require.Equal(t, http.StatusNotFound, env.do(owner, http.MethodDelete, "/workspaces/"+*second.ID+"/documents/"+*document.ID, nil).Code)

	// The same slug is fine in another workspace, not in the same one.
	require.Equal(t, http.StatusOK, env.do(owner, http.MethodPost, "/workspaces/second-space/documents", map[string]any{"title": "Ideas"}).Code)
	require.Equal(t, http.StatusUnprocessableEntity, env.do(owner, http.MethodPost, "/workspaces/first-space/documents", map[string]any{"title": "Ideas again", "slug": "ideas"}).Code)

	// Nobody outside sees it.
	require.Equal(t, http.StatusNotFound, env.do(stranger, http.MethodGet, "/workspaces/first-space/documents/ideas", nil).Code)

	// A reader of the workspace reads its documents, an editor changes them.
	strangerID := decode[Profile](t, env.do(stranger, http.MethodGet, "/profile/self", nil).Body.Bytes()).ID
	require.NoError(t, env.storage.Authz().Write(context.Background(), authz.TupleKey{Object: "workspace:" + *first.ID, Relation: "user", Subject: "user:" + *strangerID}))

	require.Equal(t, http.StatusOK, env.do(stranger, http.MethodGet, "/workspaces/first-space/documents/ideas", nil).Code)
	require.Equal(t, http.StatusNotFound, env.do(stranger, http.MethodPut, "/workspaces/first-space/documents/ideas", map[string]any{"title": "Mine"}).Code)

	require.NoError(t, env.storage.Authz().Write(context.Background(), authz.TupleKey{Object: "document:" + *document.ID, Relation: "admin", Subject: "user:" + *strangerID}))

	res = env.do(stranger, http.MethodPut, "/workspaces/first-space/documents/ideas", map[string]any{"title": "Better Ideas", "content": "body"})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Equal(t, "body", *decode[Document](t, res.Body.Bytes()).Content)

	list := decode[DocumentsResponse](t, env.do(owner, http.MethodGet, "/workspaces/first-space/documents?search=ideas&limit=5", nil).Body.Bytes())
	require.Equal(t, int64(1), list.Total)
	require.Equal(t, int64(5), list.Limit)

	// Deleting removes the tuples with the record.
	require.Equal(t, http.StatusOK, env.do(owner, http.MethodDelete, "/workspaces/first-space/documents/ideas", nil).Code)

	tuples, err = env.storage.Authz().Read(context.Background(), "document:"+*document.ID)
	require.NoError(t, err)
	require.Empty(t, tuples)

	res = env.do(owner, http.MethodPost, "/workspaces/first-space/documents", map[string]any{"title": "Again"})
	again := decode[Document](t, res.Body.Bytes())

	require.Equal(t, http.StatusOK, env.do(owner, http.MethodDelete, "/workspaces/first-space", nil).Code)
	require.Equal(t, http.StatusNotFound, env.do(owner, http.MethodGet, "/workspaces/first-space", nil).Code)

	for _, object := range []string{"workspace:" + *first.ID, "document:" + *again.ID} {
		tuples, err = env.storage.Authz().Read(context.Background(), object)
		require.NoError(t, err)
		require.Empty(t, tuples, object)
	}
}
