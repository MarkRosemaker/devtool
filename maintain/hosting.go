package maintain

import (
	"context"
	"fmt"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
)

// Hosts finds where a repository runs.
type Hosts interface {
	// RenderService is the service on Render built from github.com/owner/name,
	// and its dashboard's address, or "" where there is none.
	RenderService(ctx context.Context, owner, name string) (id, dashboard string, err error)

	// NeonProject is the Neon project holding the database the first of vars
	// holds the address of, as set on the service, or "" where none does.
	NeonProject(ctx context.Context, service string, vars []string) (string, error)
}

// recordHosting writes into devtool.json where a web app or a site runs,
// once: what is recorded is never asked again.
func recordHosting(ctx context.Context, repo engine.Repo, hosts Hosts) error {
	def, _, err := LoadDefinition(repo.Fs())
	if err != nil {
		return err
	}

	if def.Kind != KindWebapp && def.Kind != KindFaesite {
		return nil
	}

	changed := false

	if def.Render == nil {
		id, dashboard, err := hosts.RenderService(ctx, repo.Owner(), repo.Name())
		if err != nil {
			return err
		}

		if id != "" {
			def.Render, changed = &RenderService{Service: id, Dashboard: dashboard}, true
		}
	}

	var vars []string

	for _, db := range def.Resources.Databases {
		if db.Type == postgres {
			vars = append(vars, envURL(repo.Name(), db.Name, len(def.Resources.Databases) == 1))
		}
	}

	if def.Neon == nil && def.Render != nil && len(vars) > 0 {
		project, err := hosts.NeonProject(ctx, def.Render.Service, vars)
		if err != nil {
			return err
		}

		if project != "" {
			def.Neon, changed = &NeonProject{Project: project}, true
		}
	}

	if !changed {
		return nil
	}

	if err := SaveDefinition(repo.Fs(), def); err != nil {
		return fmt.Errorf("recording where it runs: %w", err)
	}

	return nil
}
