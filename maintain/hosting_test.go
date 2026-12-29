package maintain

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/afero"
)

// fakeHosts knows a service and a database by name, and counts what it was
// asked. err is its answer where it knows no service, and to Neon.
type fakeHosts struct {
	services map[string]string // service by owner/name
	projects map[string]string // project by the app's name
	err      error
	asked    []string
}

func (h *fakeHosts) RenderService(_ context.Context, owner, name string) (string, string, error) {
	h.asked = append(h.asked, "render "+owner+"/"+name)

	id := h.services[owner+"/"+name]
	if id == "" {
		return "", "", h.err
	}

	return id, "https://dashboard.render.com/web/" + id, nil
}

func (h *fakeHosts) NeonProject(_ context.Context, name string) (string, error) {
	h.asked = append(h.asked, "neon "+name)

	return h.projects[name], h.err
}

func hostingRepo(t *testing.T, def string) *fakeRepo {
	t.Helper()

	repo := &fakeRepo{}
	writeFile(t, repo.Fs(), DefinitionPath, def+"\n")

	return repo
}

func TestRecordHosting(t *testing.T) {
	hosts := &fakeHosts{}

	for _, tc := range []struct {
		name, def string
		services  map[string]string
		projects  map[string]string
		render    *RenderService
		neon      *NeonProject
		asked     []string
		unchanged bool
	}{
		{
			name:   "a web app with databases",
			def:    `{"kind": "webapp", "resources": {"databases": [{"name": "local", "type": "sqlite"}, {"name": "tasks", "type": "postgres"}]}}`,
			render: &RenderService{Service: "srv-1", Dashboard: "https://dashboard.render.com/web/srv-1"},
			neon:   &NeonProject{Project: "proj-1"},
			asked:  []string{"render user/gorepo", "neon gorepo"},
		},
		{
			name:     "a web app Render does not build, its database on Neon",
			def:      `{"kind": "webapp", "resources": {"databases": [{"name": "tasks", "type": "postgres"}]}}`,
			services: map[string]string{},
			neon:     &NeonProject{Project: "proj-1"},
			asked:    []string{"render user/gorepo", "neon gorepo"},
		},
		{
			name:   "a web app without Postgres",
			def:    `{"kind": "webapp", "resources": {"databases": [{"name": "local", "type": "sqlite"}]}}`,
			render: &RenderService{Service: "srv-1", Dashboard: "https://dashboard.render.com/web/srv-1"},
			asked:  []string{"render user/gorepo"},
		},
		{
			name:   "a site",
			def:    `{"kind": "faesite"}`,
			render: &RenderService{Service: "srv-1", Dashboard: "https://dashboard.render.com/web/srv-1"},
			asked:  []string{"render user/gorepo"},
		},
		{
			name:      "a library",
			def:       `{"kind": "library"}`,
			unchanged: true,
		},
		{
			name:      "recorded already",
			def:       `{"kind": "webapp", "render": {"service": "srv-0", "dashboard": "d"}, "neon": {"project": "p"}, "resources": {"databases": [{"name": "tasks", "type": "postgres"}]}}`,
			render:    &RenderService{Service: "srv-0", Dashboard: "d"},
			neon:      &NeonProject{Project: "p"},
			unchanged: true,
		},
		{
			name:      "a service recorded, no project named as the app",
			def:       `{"kind": "webapp", "render": {"service": "srv-0", "dashboard": "d"}, "resources": {"databases": [{"name": "tasks", "type": "postgres"}]}}`,
			projects:  map[string]string{},
			render:    &RenderService{Service: "srv-0", Dashboard: "d"},
			asked:     []string{"neon gorepo"},
			unchanged: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hosts.asked, hosts.projects = nil, map[string]string{"gorepo": "proj-1"}
			hosts.services = map[string]string{"user/gorepo": "srv-1"}

			if tc.services != nil {
				hosts.services = tc.services
			}

			if tc.projects != nil {
				hosts.projects = tc.projects
			}

			repo := hostingRepo(t, tc.def)

			if err := recordHosting(t.Context(), repo, hosts); err != nil {
				t.Fatal(err)
			}

			def := loadDef(t, repo)
			if def.Render != tc.render && (def.Render == nil || tc.render == nil || *def.Render != *tc.render) {
				t.Errorf("render = %+v, want %+v", def.Render, tc.render)
			}

			if def.Neon != tc.neon && (def.Neon == nil || tc.neon == nil || *def.Neon != *tc.neon) {
				t.Errorf("neon = %+v, want %+v", def.Neon, tc.neon)
			}

			if !slices.Equal(hosts.asked, tc.asked) {
				t.Errorf("asked %q, want %q", hosts.asked, tc.asked)
			}

			b, err := afero.ReadFile(repo.Fs(), DefinitionPath)
			if err != nil {
				t.Fatal(err)
			}

			if got := string(b) == tc.def+"\n"; got != tc.unchanged {
				t.Errorf("devtool.json =\n%s\nunchanged %v, want %v", b, got, tc.unchanged)
			}
		})
	}
}

// TestRecordHostingNowhere: a web app Render does not build, and no project
// on Neon is named as, is left alone, and asked about again next time.
func TestRecordHostingNowhere(t *testing.T) {
	const def = `{"kind": "webapp", "resources": {"databases": [{"name": "tasks", "type": "postgres"}]}}`

	hosts := &fakeHosts{}
	repo := hostingRepo(t, def)

	if err := recordHosting(t.Context(), repo, hosts); err != nil {
		t.Fatal(err)
	}

	if b, _ := afero.ReadFile(repo.Fs(), DefinitionPath); string(b) != def+"\n" {
		t.Errorf("devtool.json =\n%s", b)
	}

	if want := []string{"render user/gorepo", "neon gorepo"}; !slices.Equal(hosts.asked, want) {
		t.Errorf("asked %q, want %q", hosts.asked, want)
	}
}

func TestRecordHostingFails(t *testing.T) {
	failed := errors.New("failed")
	refused := fmt.Errorf("%w: 403 Forbidden", ErrRefused)

	const def = `{"kind": "webapp", "resources": {"databases": [{"name": "tasks", "type": "postgres"}]}}`

	for _, tc := range []struct {
		name    string
		hosts   *fakeHosts
		wantErr error
		render  bool
	}{
		{"render failed", &fakeHosts{err: failed}, failed, false},
		{"neon failed", &fakeHosts{services: map[string]string{"user/gorepo": "srv-1"}, err: failed}, failed, true},
		{"render refused", &fakeHosts{err: refused}, nil, false},
		{"neon refused", &fakeHosts{services: map[string]string{"user/gorepo": "srv-1"}, err: refused}, nil, true},
	} {
		repo := hostingRepo(t, def)

		if err := recordHosting(t.Context(), repo, tc.hosts); !errors.Is(err, tc.wantErr) || (tc.wantErr == nil) != (err == nil) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.wantErr)
		}

		// The service found is kept whatever stopped the asking.
		got, _, err := LoadDefinition(repo.Fs())
		if err != nil {
			t.Fatal(err)
		}

		if (got.Render != nil) != tc.render || got.Neon != nil {
			t.Errorf("%s: recorded %+v and %+v", tc.name, got.Render, got.Neon)
		}
	}
}

// TestReadmeLinksHosting: a web app's README links its service and its
// database.
func TestReadmeLinksHosting(t *testing.T) {
	repo := hostingRepo(t, `{"kind": "webapp", "render": {"service": "srv-1", "dashboard": "https://dashboard.render.com/web/srv-1"}, "neon": {"project": "proj-1"}}`)

	if err := ReadmeTask(repo, 50).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	b, err := afero.ReadFile(repo.Fs(), "README.md")
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"[![Render](https://img.shields.io/badge/Render-service-46E3B7?logo=render&logoColor=white)](https://dashboard.render.com/web/srv-1)",
		"[![Neon](https://img.shields.io/badge/Neon-database-00E599?logo=neon&logoColor=white)](https://console.neon.tech/app/projects/proj-1)",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("README.md =\n%s\nwant %s", b, want)
		}
	}

	repo = hostingRepo(t, `{"kind": "webapp"}`)
	if err := ReadmeTask(repo, 50).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if b, _ := afero.ReadFile(repo.Fs(), "README.md"); strings.Contains(string(b), "Render") || strings.Contains(string(b), "Neon") {
		t.Errorf("README.md links where it runs without knowing:\n%s", b)
	}
}

// TestUpdateRecordsHosting: the update task records where a site runs,
// given hosts to ask.
func TestUpdateRecordsHosting(t *testing.T) {
	repo := &fakeRepo{output: []byte("2025\n")}
	hugoModule(t, repo.Fs())
	writeFile(t, repo.Fs(), DefinitionPath, `{"kind": "faesite"}`+"\n")

	hosts := &fakeHosts{services: map[string]string{"user/gorepo": "srv-1"}}
	if err := UpdateTask(repo, UpdateOptions{Holder: "H", Version: "v1.0.0", Hosts: hosts}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if def := loadDef(t, repo); def.Render == nil || def.Render.Service != "srv-1" {
		t.Errorf("render = %+v, want srv-1", def.Render)
	}
}
