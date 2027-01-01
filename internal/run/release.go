package run

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/MarkRosemaker/devtool-engine/event"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/release"
)

// Release builds the repository target names, "owner/name" or a name the
// list holds once, from its default branch, and publishes it as a GitHub
// release, as its devtool.json declares.
func (s *Service) Release(ctx context.Context, target string) error {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return err
	}

	owner, name, err := resolve(cfg, target)
	if err != nil {
		return err
	}

	key := event.Key(owner, name)

	event.Emit(s.events, event.Event{Kind: event.RunStart, Repos: []string{key}})
	defer event.Emit(s.events, event.Event{Kind: event.RunDone})

	// The build fetches what the repository requires, private modules
	// included.
	if err := s.authenticate(ctx, owners(cfg)); err != nil {
		return err
	}

	repo, err := s.repos.open(ctx, owner, name)
	if err != nil {
		return fmt.Errorf("opening %s: %w", key, err)
	}

	// What an earlier build left is not released.
	if err := repo.HardReset(); err != nil {
		return fmt.Errorf("resetting %s: %w", key, err)
	}

	if err := repo.Pull(ctx); err != nil {
		return fmt.Errorf("pulling %s: %w", key, err)
	}

	err = release.Do(ctx, repo, s.releases, release.System, s.events)
	if err != nil {
		return &RepoFailed{Err: err}
	}

	return nil
}

// resolve is the repository of the list target names: "owner/name", or a
// name only one owner holds, in any case.
func resolve(cfg config.Config, target string) (owner, name string, err error) {
	if owner, name, ok := strings.Cut(target, "/"); ok {
		if _, _, known := lookupRepo(cfg, owner, name); !known {
			return "", "", fmt.Errorf("the list holds no %s", target)
		}

		return owner, name, nil
	}

	var found []string

	for o, v := range cfg.ByIndex() {
		for n := range v.Repositories.ByIndex() {
			if strings.EqualFold(n, target) {
				found = append(found, event.Key(o, n))
			}
		}
	}

	switch len(found) {
	case 0:
		return "", "", fmt.Errorf("the list holds no repository named %s", target)
	case 1:
		owner, name, _ = strings.Cut(found[0], "/")

		return owner, name, nil
	default:
		slices.Sort(found)

		return "", "", fmt.Errorf("more than one repository is named %s: say which of %s", target, strings.Join(found, ", "))
	}
}
