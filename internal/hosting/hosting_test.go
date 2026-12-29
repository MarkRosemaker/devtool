package hosting_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// fakeRender has services, a page of 100 at a time, and their variables.
type fakeRender struct {
	render.UnimplementedService

	services []render.Service
	vars     map[string][]render.EnvVarKeyValue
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

func (f *fakeRender) GetEnvVarsForService(_ context.Context, service string, p *render.GetEnvVarsForServiceParams) (render.EnvVarWithCursors, error) {
	vars := f.vars[service]

	start := 0
	for i, v := range vars {
		if v.Key == p.Cursor {
			start = i + 1
		}
	}

	var page render.EnvVarWithCursors
	for _, v := range vars[start:min(start+p.Limit, len(vars))] {
		page = append(page, render.EnvVarWithCursor{EnvVar: v, Cursor: render.Cursor(v.Key)})
	}

	return page, nil
}

// fakeNeon has one organization, whose projects each have endpoints.
type fakeNeon struct {
	neon.UnimplementedService

	endpoints map[string][]string // by project
	listed    int
}

func (f *fakeNeon) GetCurrentUserOrganizations(context.Context) (*neon.OrganizationsResponse, error) {
	return &neon.OrganizationsResponse{Organizations: neon.Organizations{{ID: "org-1"}}}, nil
}

func (f *fakeNeon) ListProjects(_ context.Context, p *neon.ListProjectsParams) (*neon.Projects, error) {
	f.listed++

	if p.OrgID != "org-1" {
		return nil, fmt.Errorf("projects of %q", p.OrgID)
	}

	var res neon.Projects
	for id := range f.endpoints {
		res.Projects = append(res.Projects, neon.ProjectListItem{ID: id})
	}

	return &res, nil
}

func (f *fakeNeon) ListProjectEndpoints(_ context.Context, project string) (*neon.EndpointsResponse, error) {
	var res neon.EndpointsResponse
	for _, id := range f.endpoints[project] {
		res.Endpoints = append(res.Endpoints, neon.Endpoint{ID: id, ProjectID: project})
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
	fr := &fakeRender{vars: map[string][]render.EnvVarKeyValue{
		"srv-app": {
			{Key: "AUTH_USER", Value: "alice"},
			{Key: "APP_DATABASE_URL", Value: "postgresql://u:p@ep-cool-darkness-123456-pooler.c-2.us-east-2.aws.neon.tech/neondb?sslmode=require"},
			{Key: "APP_TASKS_DATABASE_URL", Value: "postgresql://u:p@ep-other-1.us-east-2.aws.neon.tech/tasks"},
		},
		"srv-elsewhere": {{Key: "APP_DATABASE_URL", Value: "postgres://u:p@db.example.com/app"}},
	}}
	// The database's variable on a second page of them.
	for i := range 120 {
		fr.vars["srv-many"] = append(fr.vars["srv-many"], render.EnvVarKeyValue{Key: fmt.Sprintf("VAR_%d", i)})
	}

	fr.vars["srv-many"] = append(fr.vars["srv-many"], fr.vars["srv-app"][1])

	fn := &fakeNeon{endpoints: map[string][]string{
		"proj-a": {"ep-cool-darkness-123456"},
		"proj-b": {"ep-other-1", "ep-other-2"},
	}}

	f := hosting.New(rendertest.NewClient(t, fr), neontest.NewClient(t, fn))

	for _, tc := range []struct {
		service string
		vars    []string
		want    string
	}{
		{"srv-app", []string{"APP_DATABASE_URL"}, "proj-a"},
		{"srv-app", []string{"APP_TASKS_DATABASE_URL", "APP_DATABASE_URL"}, "proj-b"},
		{"srv-app", []string{"APP_MISSING_DATABASE_URL", "APP_DATABASE_URL"}, "proj-a"},
		{"srv-app", []string{"AUTH_USER"}, ""},
		{"srv-elsewhere", []string{"APP_DATABASE_URL"}, ""},
		{"srv-many", []string{"APP_DATABASE_URL"}, "proj-a"},
	} {
		got, err := f.NeonProject(t.Context(), tc.service, tc.vars)
		if err != nil {
			t.Fatal(err)
		}

		if got != tc.want {
			t.Errorf("%s %v: %q, want %q", tc.service, tc.vars, got, tc.want)
		}
	}

	if fn.listed != 1 {
		t.Errorf("listed the projects %d times, want once", fn.listed)
	}
}

// TestWithoutNeon: without Neon's key, no database is looked for.
func TestWithoutNeon(t *testing.T) {
	f := hosting.New(rendertest.NewClient(t, &fakeRender{}), nil)

	if got, err := f.NeonProject(t.Context(), "srv-app", []string{"APP_DATABASE_URL"}); got != "" || err != nil {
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

type refusingVars struct{ *fakeRender }

func (refusingVars) GetEnvVarsForService(context.Context, string, *render.GetEnvVarsForServiceParams) (render.EnvVarWithCursors, error) {
	return nil, server.NewError(http.StatusForbidden, errors.New("forbidden"))
}

// TestRefusedKey: a key the host refuses is marked so, and other failures are not.
func TestRefusedKey(t *testing.T) {
	f := hosting.New(rendertest.NewClient(t, refusingVars{&fakeRender{}}), neontest.NewClient(t, &fakeNeon{}))

	_, err := f.NeonProject(t.Context(), "srv-app", []string{"APP_DATABASE_URL"})
	if !errors.Is(err, maintain.ErrRefused) || !strings.Contains(err.Error(), "reading the service's variables on Render: the host refused the key: ") {
		t.Errorf("got %v, want the refusal marked", err)
	}

	// 501, as the unimplemented fake answers, is a failure.
	if _, _, err := hosting.New(rendertest.NewClient(t, refusing{}), nil).RenderService(t.Context(), "alice", "app"); err == nil || errors.Is(err, maintain.ErrRefused) {
		t.Errorf("got %v, want a failure that is no refusal", err)
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv(hosting.RenderKeyEnv, "")
	t.Setenv(hosting.NeonKeyEnv, "x")

	if f, err := hosting.FromEnv(); f != nil || err != nil {
		t.Errorf("%v, %v; want no finder without Render's key", f, err)
	}

	t.Setenv(hosting.RenderKeyEnv, "x")

	if f, err := hosting.FromEnv(); f == nil || err != nil {
		t.Errorf("%v, %v; want a finder", f, err)
	}

	t.Setenv(hosting.NeonKeyEnv, "")

	f, err := hosting.FromEnv()
	if f == nil || err != nil {
		t.Fatalf("%v, %v; want a finder without Neon's key too", f, err)
	}

	if got, err := f.NeonProject(t.Context(), "srv-app", []string{"APP_DATABASE_URL"}); got != "" || err != nil {
		t.Errorf("%q, %v; want no database looked for", got, err)
	}
}
