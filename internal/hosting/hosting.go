// Package hosting finds where a repository runs: its service on Render, and
// the Neon project its databases are on.
package hosting

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

	projectsOnce sync.Once
	projects     map[string][]string // project IDs by name, in lower case
	projectsErr  error
}

// FromEnv is a finder with the keys in the environment, each asking only
// its own host, or nil where neither is set.
func FromEnv() (*Finder, error) {
	var (
		r   *render.Client
		n   *neon.Client
		err error
	)

	if os.Getenv(RenderKeyEnv) != "" {
		if r, err = render.NewClient(); err != nil {
			return nil, err
		}
	}

	if os.Getenv(NeonKeyEnv) != "" {
		if n, err = neon.NewClient(); err != nil {
			return nil, err
		}
	}

	if r == nil && n == nil {
		return nil, nil //nolint:nilnil // no key, no finder
	}

	return New(r, n), nil
}

// New is a finder asking these clients; either may be nil.
func New(r *render.Client, n *neon.Client) *Finder {
	return &Finder{render: r, neon: n}
}

// RenderService is the service built from github.com/owner/name, with its
// dashboard's address, or "" where Render builds none from it.
func (f *Finder) RenderService(ctx context.Context, owner, name string) (id, dashboard string, err error) {
	if f.render == nil {
		return "", "", nil
	}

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

// NeonProject is the Neon project named as the app is, in any case, or ""
// where none is, or more than one.
func (f *Finder) NeonProject(ctx context.Context, name string) (string, error) {
	if f.neon == nil {
		return "", nil
	}

	f.projectsOnce.Do(func() { f.projects, f.projectsErr = f.listProjects(ctx) })

	if f.projectsErr != nil {
		return "", fmt.Errorf("listing the projects on Neon: %w", refusal(f.projectsErr))
	}

	ids := f.projects[strings.ToLower(name)]
	if len(ids) > 1 {
		slog.WarnContext(ctx, "more than one project on Neon is named as the app: none is recorded",
			slog.String("app", name), slog.Any("projects", ids))
	}

	if len(ids) != 1 {
		return "", nil
	}

	return ids[0], nil
}

// listProjects maps the name of every project, in each of the organizations
// the key sees, in lower case, to their IDs.
func (f *Finder) listProjects(ctx context.Context) (map[string][]string, error) {
	orgs, err := f.neon.GetCurrentUserOrganizations(ctx)
	if err != nil {
		return nil, err
	}

	named := map[string][]string{}

	for _, org := range orgs.Organizations {
		for cursor := ""; ; {
			projects, err := f.neon.ListProjects(ctx, &neon.ListProjectsParams{OrgID: org.ID, Limit: 400, Cursor: cursor})
			if err != nil {
				return nil, err
			}

			for _, p := range projects.Projects {
				name := strings.ToLower(p.Name)
				named[name] = append(named[name], p.ID)
			}

			if len(projects.Projects) < 400 || projects.Pagination.Cursor == "" {
				break
			}

			cursor = projects.Pagination.Cursor
		}
	}

	return named, nil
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
