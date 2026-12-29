// Package hosting finds where a repository runs: its service on Render, and
// the Neon project its databases are on.
package hosting

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/go-api-libs/api"
	"github.com/go-api-libs/neon/pkg/neon"
	"github.com/go-api-libs/render/pkg/render"
)

// RenderKeyEnv and NeonKeyEnv are where the libraries read their keys.
const (
	RenderKeyEnv = "RENDER_API_KEY"
	NeonKeyEnv   = "NEON_API_KEY"
)

// Finder asks Render and Neon, each once however many repositories ask it.
type Finder struct {
	render *render.Client
	neon   *neon.Client

	servicesOnce sync.Once
	services     map[string]render.Service // by repository, as owner/name in lower case
	servicesErr  error

	endpointsOnce sync.Once
	endpoints     map[string]string // project by compute endpoint
	endpointsErr  error
}

// FromEnv is a finder with the keys in the environment, or nil where Render's
// is not set: Neon's alone finds nothing, since a database is found through
// its service's variables.
func FromEnv() (*Finder, error) {
	if os.Getenv(RenderKeyEnv) == "" {
		return nil, nil //nolint:nilnil // no key, no finder
	}

	r, err := render.NewClient()
	if err != nil {
		return nil, err
	}

	var n *neon.Client
	if os.Getenv(NeonKeyEnv) != "" {
		if n, err = neon.NewClient(); err != nil {
			return nil, err
		}
	}

	return New(r, n), nil
}

// New is a finder asking these clients; n may be nil.
func New(r *render.Client, n *neon.Client) *Finder {
	return &Finder{render: r, neon: n}
}

// RenderService is the service built from github.com/owner/name, with its
// dashboard's address, or "" where Render builds none from it.
func (f *Finder) RenderService(ctx context.Context, owner, name string) (id, dashboard string, err error) {
	f.servicesOnce.Do(func() { f.services, f.servicesErr = f.listServices(ctx) })

	if f.servicesErr != nil {
		return "", "", fmt.Errorf("listing the services on Render: %w", refusal(f.servicesErr))
	}

	s, ok := f.services[strings.ToLower(owner+"/"+name)]
	if !ok {
		return "", "", nil
	}

	return s.ID, s.DashboardURL, nil
}

func (f *Finder) listServices(ctx context.Context) (map[string]render.Service, error) {
	services := map[string]render.Service{}

	for cursor := ""; ; {
		page, err := f.render.ListServices(ctx, &render.ListServicesParams{Limit: 100, Cursor: cursor})
		if err != nil {
			return nil, err
		}

		for _, s := range page {
			if repo, ok := gitHubRepo(s.Service.Repo); ok {
				services[repo] = s.Service
			}
		}

		if len(page) < 100 {
			return services, nil
		}

		cursor = string(page[len(page)-1].Cursor)
	}
}

// gitHubRepo is owner/name, in lower case, of a repository on GitHub.
func gitHubRepo(repo string) (string, bool) {
	u, err := url.Parse(repo)
	if err != nil || !strings.EqualFold(u.Host, "github.com") {
		return "", false
	}

	return strings.ToLower(strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")), true
}

// NeonProject is the Neon project of the first of the variables, set on the
// service, that holds a database on Neon, or "" where none does or there is
// no key for Neon.
func (f *Finder) NeonProject(ctx context.Context, service string, vars []string) (string, error) {
	if f.neon == nil {
		return "", nil
	}

	set := map[string]string{}

	for cursor := ""; ; {
		page, err := f.render.GetEnvVarsForService(ctx, service, &render.GetEnvVarsForServiceParams{Limit: 100, Cursor: cursor})
		if err != nil {
			return "", fmt.Errorf("reading the service's variables on Render: %w", refusal(err))
		}

		for _, v := range page {
			set[v.EnvVar.Key] = v.EnvVar.Value
		}

		if len(page) < 100 {
			break
		}

		cursor = string(page[len(page)-1].Cursor)
	}

	f.endpointsOnce.Do(func() { f.endpoints, f.endpointsErr = f.listEndpoints(ctx) })

	if f.endpointsErr != nil {
		return "", fmt.Errorf("listing the databases on Neon: %w", refusal(f.endpointsErr))
	}

	for _, name := range vars {
		if project, ok := f.endpoints[endpoint(set[name])]; ok {
			return project, nil
		}
	}

	return "", nil
}

// endpoint is the Neon compute endpoint a database URL connects to, such as
// ep-cool-darkness-123456 for one at ep-cool-darkness-123456-pooler.….neon.tech.
func endpoint(dbURL string) string {
	u, err := url.Parse(dbURL)
	if err != nil {
		return ""
	}

	label, _, _ := strings.Cut(u.Hostname(), ".")

	return strings.TrimSuffix(label, "-pooler")
}

// listEndpoints maps each compute endpoint of every project, in each of the
// organizations the key sees, to its project.
func (f *Finder) listEndpoints(ctx context.Context) (map[string]string, error) {
	orgs, err := f.neon.GetCurrentUserOrganizations(ctx)
	if err != nil {
		return nil, err
	}

	endpoints := map[string]string{}

	for _, org := range orgs.Organizations {
		for cursor := ""; ; {
			projects, err := f.neon.ListProjects(ctx, &neon.ListProjectsParams{OrgID: org.ID, Limit: 400, Cursor: cursor})
			if err != nil {
				return nil, err
			}

			for _, p := range projects.Projects {
				eps, err := f.neon.ListProjectEndpoints(ctx, p.ID)
				if err != nil {
					return nil, err
				}

				for _, ep := range eps.Endpoints {
					endpoints[ep.ID] = p.ID
				}
			}

			if len(projects.Projects) < 400 || projects.Pagination.Cursor == "" {
				break
			}

			cursor = projects.Pagination.Cursor
		}
	}

	return endpoints, nil
}

// refusal is err, marked as maintain.ErrRefused where the host answered that
// the key may not read it.
func refusal(err error) error {
	if e, ok := errors.AsType[*api.Error](err); ok && e.Response != nil {
		switch e.Response.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("%w: %w", maintain.ErrRefused, err)
		}
	}

	return err
}
