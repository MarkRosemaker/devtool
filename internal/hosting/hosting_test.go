package hosting_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/MarkRosemaker/devtool/internal/hosting"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/go-api-libs/api/server"
	"github.com/go-api-libs/neon/pkg/neon"
	"github.com/go-api-libs/neon/pkg/neon/neontest"
	"github.com/go-api-libs/render/pkg/render"
	"github.com/go-api-libs/render/pkg/render/rendertest"
)

// fakeRender has services, a page of 100 at a time.
type fakeRender struct {
	render.UnimplementedService

	services []render.Service
	listed   int
}

func (f *fakeRender) ListServices(_ context.Context, p *render.ListServicesParams) (render.ServiceList, error) {
	f.listed++

	start := 0
	for i, s := range f.services {
		if s.ID == p.Cursor {
			start = i + 1
		}
	}

	var page render.ServiceList
	for _, s := range f.services[start:min(start+p.Limit, len(f.services))] {
		page = append(page, render.ServiceWithCursor{Service: s, Cursor: render.Cursor(s.ID)})
	}

	return page, nil
}

// fakeNeon has one organization, and its projects' names by ID.
type fakeNeon struct {
	neon.UnimplementedService

	projects map[string]string
	listed   int
	refuse   bool
	// noCursor leaves a page without the cursor to the next.
	noCursor bool
}

func (f *fakeNeon) GetCurrentUserOrganizations(context.Context) (*neon.OrganizationsResponse, error) {
	if f.refuse {
		return nil, server.NewError(http.StatusUnauthorized, errors.New("unauthorized"))
	}

	return &neon.OrganizationsResponse{Organizations: neon.Organizations{{ID: "org-1"}}}, nil
}

// ListProjects gives the projects a page of two at a time, where two are asked for.
func (f *fakeNeon) ListProjects(_ context.Context, p *neon.ListProjectsParams) (*neon.Projects, error) {
	f.listed++

	if p.OrgID != "org-1" {
		return nil, fmt.Errorf("projects of %q", p.OrgID)
	}

	ids := slices.Sorted(maps.Keys(f.projects))
	start := 0

	if p.Cursor != "" {
		start = slices.Index(ids, p.Cursor) + 1
	}

	var res neon.Projects

	for _, id := range ids[start:min(start+p.Limit, len(ids))] {
		res.Projects = append(res.Projects, neon.ProjectListItem{ID: id, Name: f.projects[id]})
		if !f.noCursor {
			res.Pagination.Cursor = id
		}
	}

	return &res, nil
}

func TestRenderService(t *testing.T) {
	fr := &fakeRender{}
	for i := range 150 {
		fr.services = append(fr.services, render.Service{
			ID: fmt.Sprintf("srv-%d", i), Repo: fmt.Sprintf("https://github.com/alice/repo%d", i),
			DashboardURL: fmt.Sprintf("https://dashboard.render.com/web/srv-%d", i),
		})
	}

	fr.services = append(fr.services,
		render.Service{ID: "srv-site", Repo: "https://github.com/Alice/Site.git", DashboardURL: "https://dashboard.render.com/static/srv-site"},
		render.Service{ID: "srv-image", ImagePath: "docker.io/alice/app"},
		render.Service{ID: "srv-gitlab", Repo: "https://gitlab.com/alice/app"},
	)

	f := hosting.New(rendertest.NewClient(t, fr), nil)

	for _, tc := range []struct{ owner, name, id, dashboard string }{
		{"alice", "repo3", "srv-3", "https://dashboard.render.com/web/srv-3"},
		{"alice", "repo149", "srv-149", "https://dashboard.render.com/web/srv-149"},
		{"alice", "site", "srv-site", "https://dashboard.render.com/static/srv-site"},
		{"ALICE", "Site", "srv-site", "https://dashboard.render.com/static/srv-site"},
		{"alice", "app", "", ""},
		{"bob", "repo3", "", ""},
	} {
		id, dashboard, err := f.RenderService(t.Context(), tc.owner, tc.name)
		if err != nil {
			t.Fatal(err)
		}

		if id != tc.id || dashboard != tc.dashboard {
			t.Errorf("%s/%s: %q %q, want %q %q", tc.owner, tc.name, id, dashboard, tc.id, tc.dashboard)
		}
	}

	if fr.listed != 2 {
		t.Errorf("listed the services %d times, want twice, a page of 100 each, for every repository asked", fr.listed)
	}
}

func TestNeonProject(t *testing.T) {
	fn := &fakeNeon{projects: map[string]string{
		"proj-a": "estate", "proj-b": "LSO", "proj-c": "twice", "proj-d": "twice",
	}}

	f := hosting.New(rendertest.NewClient(t, &fakeRender{}), neontest.NewClient(t, fn))

	for name, want := range map[string]string{
		"estate": "proj-a",
		"Estate": "proj-a",
		"lso":    "proj-b",
		"other":  "",
		"twice":  "",
	} {
		got, err := f.NeonProject(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}

		if got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}

	if fn.listed != 1 {
		t.Errorf("listed the projects %d times, want once", fn.listed)
	}
}

// TestNeonProjectPages: the projects are read past a full page.
func TestNeonProjectPages(t *testing.T) {
	fn := &fakeNeon{projects: map[string]string{}}
	for i := range 401 {
		fn.projects[fmt.Sprintf("proj-%03d", i)] = fmt.Sprintf("app-%d", i)
	}

	f := hosting.New(nil, neontest.NewClient(t, fn))

	if got, err := f.NeonProject(t.Context(), "app-400"); got != "proj-400" || err != nil {
		t.Errorf("%q, %v; want proj-400", got, err)
	}

	// A full page without a cursor is the last one read.
	fn.noCursor, fn.listed = true, 0
	f = hosting.New(nil, neontest.NewClient(t, fn))

	if got, err := f.NeonProject(t.Context(), "app-400"); got != "" || err != nil || fn.listed != 1 {
		t.Errorf("%q, %v, listed %d times; want one page read", got, err, fn.listed)
	}
}

// TestWithoutNeon: without Neon's key, no database is looked for.
func TestWithoutNeon(t *testing.T) {
	f := hosting.New(rendertest.NewClient(t, &fakeRender{}), nil)

	if got, err := f.NeonProject(t.Context(), "app"); got != "" || err != nil {
		t.Errorf("%q, %v; want nothing", got, err)
	}
}

type refusing struct{ render.UnimplementedService }

// TestRefused: a refusal is said, for each repository that asks.
func TestRefused(t *testing.T) {
	f := hosting.New(rendertest.NewClient(t, refusing{}), nil)

	for range 2 {
		_, _, err := f.RenderService(t.Context(), "alice", "app")
		if err == nil || !strings.Contains(err.Error(), "listing the services on Render") {
			t.Fatalf("got %v, want the refusal said", err)
		}
	}
}

// TestRefusedKey: a key the host refuses is marked so, and other failures are not.
func TestRefusedKey(t *testing.T) {
	f := hosting.New(nil, neontest.NewClient(t, &fakeNeon{refuse: true}))

	_, err := f.NeonProject(t.Context(), "app")
	if !errors.Is(err, maintain.ErrRefused) || !strings.Contains(err.Error(), "listing the projects on Neon: the host refused the key: ") {
		t.Errorf("got %v, want the refusal marked", err)
	}

	f = hosting.New(rendertest.NewClient(t, refusingRender{}), nil)
	if _, _, err := f.RenderService(t.Context(), "alice", "app"); !errors.Is(err, maintain.ErrRefused) {
		t.Errorf("got %v, want the refusal marked", err)
	}

	// 501, as the unimplemented fake answers, is a failure.
	if _, _, err := hosting.New(rendertest.NewClient(t, refusing{}), nil).RenderService(t.Context(), "alice", "app"); err == nil || errors.Is(err, maintain.ErrRefused) {
		t.Errorf("got %v, want a failure that is no refusal", err)
	}
}

type refusingRender struct{ render.UnimplementedService }

func (refusingRender) ListServices(context.Context, *render.ListServicesParams) (render.ServiceList, error) {
	return nil, server.NewError(http.StatusForbidden, errors.New("forbidden"))
}

func TestFromEnv(t *testing.T) {
	t.Setenv(hosting.RenderKeyEnv, "")
	t.Setenv(hosting.NeonKeyEnv, "")

	if f, err := hosting.FromEnv(); f != nil || err != nil {
		t.Errorf("%v, %v; want no finder without a key", f, err)
	}

	// Each key asks its own host alone.
	t.Setenv(hosting.NeonKeyEnv, "x")

	f, err := hosting.FromEnv()
	if f == nil || err != nil {
		t.Fatalf("%v, %v; want a finder with Neon's key alone", f, err)
	}

	if id, _, err := f.RenderService(t.Context(), "alice", "app"); id != "" || err != nil {
		t.Errorf("%q, %v; want no service looked for", id, err)
	}

	t.Setenv(hosting.NeonKeyEnv, "")
	t.Setenv(hosting.RenderKeyEnv, "x")

	if f, err = hosting.FromEnv(); f == nil || err != nil {
		t.Fatalf("%v, %v; want a finder with Render's key alone", f, err)
	}

	if got, err := f.NeonProject(t.Context(), "app"); got != "" || err != nil {
		t.Errorf("%q, %v; want no database looked for", got, err)
	}
}
