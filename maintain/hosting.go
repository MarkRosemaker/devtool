package maintain

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
)

// ErrRefused is a host that would not answer with the key it was given. It
// stops what is recorded, and is no failure: what was found is kept.
var ErrRefused = errors.New("the host refused the key")

// Hosts finds where a repository runs. An error that is ErrRefused is a
// refusal; any other is a failure.
type Hosts interface {
	// RenderService is the service on Render built from github.com/owner/name,
	// and its dashboard's address, or "" where there is none.
	RenderService(ctx context.Context, owner, name string) (id, dashboard string, err error)

	// NeonProject is the Neon project named as the app is, or "" where none
	// is.
	NeonProject(ctx context.Context, name string) (string, error)
}

// recordHosting writes into devtool.json where a web app or a site runs,
// once: what is recorded is never asked again. A host that refuses its key
// is warned of, and asked again next time.
func recordHosting(ctx context.Context, repo engine.Repo, hosts Hosts) error {
	def, _, err := LoadDefinition(repo.Fs())
	if err != nil {
		return err
	}

	if def.Kind != KindWebapp && def.Kind != KindFaesite {
		return nil
	}

	changed := false

	// What was found is kept whatever stops the asking.
	save := func(err error) error {
		if errors.Is(err, ErrRefused) {
			slog.WarnContext(ctx, "where it runs is not all recorded", slog.String("error", err.Error()))

			err = nil
		}

		if changed {
			if serr := SaveDefinition(repo.Fs(), def); serr != nil {
				return errors.Join(err, fmt.Errorf("recording where it runs: %w", serr))
			}
		}

		return err
	}

	if def.Render == nil {
		id, dashboard, err := hosts.RenderService(ctx, repo.Owner(), repo.Name())
		if err != nil {
			return save(err)
		}

		if id != "" {
			def.Render, changed = &RenderService{Service: id, Dashboard: dashboard}, true
		}
	}

	if def.Neon == nil && hasPostgres(def) {
		project, err := hosts.NeonProject(ctx, repo.Name())
		if err != nil {
			return save(err)
		}

		if project != "" {
			def.Neon, changed = &NeonProject{Project: project}, true
		}
	}

	return save(nil)
}

// hasPostgres reports whether the app keeps a database in Postgres, which is
// what Neon holds.
func hasPostgres(def Definition) bool {
	return slices.ContainsFunc(def.Resources.Databases, func(db Database) bool { return db.Type == postgres })
}
