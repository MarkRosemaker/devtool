package run

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/MarkRosemaker/devtool-engine/event"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/release"
	"github.com/MarkRosemaker/ordmap"
)

func TestResolve(t *testing.T) {
	cfg := testConfig()

	// A name two owners hold.
	var more ordmap.OrderedMap[string, *config.Repository]
	more.Set("API", &config.Repository{})
	cfg.Set("faetools", config.Owner{Organization: true, Repositories: more})

	for _, tc := range []struct {
		target, want, err string
	}{
		{"MarkRosemaker/gorepo", "MarkRosemaker/gorepo", ""},
		{"gorepo", "MarkRosemaker/gorepo", ""},
		{"GoRepo", "MarkRosemaker/gorepo", ""},
		{"go-api-libs/api", "go-api-libs/api", ""},
		{"MarkRosemaker/nothing", "", "the list holds no MarkRosemaker/nothing"},
		{"nothing", "", "the list holds no repository named nothing"},
		{"api", "", "more than one repository is named api: say which of faetools/API, go-api-libs/api"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			owner, name, err := resolve(cfg, tc.target)
			if tc.err != "" {
				if err == nil || err.Error() != tc.err {
					t.Errorf("got %v, want %q", err, tc.err)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got := owner + "/" + name; got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

// releases is a host with no release yet, which keeps what is published.
type releases struct {
	published []string
	assets    map[string]string
}

func (*releases) Latest(context.Context, string, string) (release.Published, bool, error) {
	return release.Published{}, false, nil
}

func (h *releases) Create(_ context.Context, owner, name string, d release.Draft) (int64, error) {
	h.published = append(h.published, owner+"/"+name+" "+d.Tag)

	return 1, nil
}

func (h *releases) Upload(_ context.Context, _, _ string, _ int64, asset string, r io.Reader, _ int64) error {
	b, err := io.ReadAll(r)
	h.assets = map[string]string{asset: string(b)}

	return err
}

func (*releases) Publish(_ context.Context, owner, name string, _ int64) (string, error) {
	return "https://github.com/" + owner + "/" + name + "/releases/latest", nil
}

func (*releases) Delete(context.Context, string, string, int64) error { return nil }

// TestRelease: the repository is looked up by its name, pulled and released,
// and the run around it reported.
func TestRelease(t *testing.T) {
	svc, src, rec := portfolio(t, `{"alice": {"repositories": {"game": {}}}}`)

	src.add("alice", "game", map[string]string{
		"devtool.json": `{"release": {"version": "0.1", "make": "apk", "assets": {"game.apk": "bin/game.apk"}}}`,
		"Makefile":     "apk:\n\tmkdir -p bin\n\techo $(VERSION_NAME) > bin/game.apk\n",
		".gitignore":   "bin/\n",
	})

	h := &releases{}
	svc.releases = h

	if err := svc.Release(t.Context(), "game"); err != nil {
		t.Fatal(err)
	}

	if want := []string{"alice/game v0.1.1"}; !slices.Equal(h.published, want) {
		t.Errorf("published %q, want %q", h.published, want)
	}

	if got := h.assets["game.apk"]; got != "0.1.1\n" {
		t.Errorf("game.apk = %q", got)
	}

	if r := src.repo("alice/game"); r == nil || r.pulls != 1 {
		t.Error("want the repository pulled once")
	}

	if n := len(rec.of(event.RunStart)); n != 1 {
		t.Errorf("%d run_start, want 1", n)
	}

	if n := len(rec.of(event.RunDone)); n != 1 {
		t.Errorf("%d run_done, want 1", n)
	}

	if got := rec.of(event.Released); len(got) != 1 || got[0].Release != "https://github.com/alice/game/releases/latest" {
		t.Errorf("released %+v", got)
	}
}

// TestReleaseFails: what fails is returned as the repository's failure,
// which the command reports rather than raises.
func TestReleaseFails(t *testing.T) {
	svc, src, _ := portfolio(t, `{"alice": {"repositories": {"game": {}}}}`)
	src.add("alice", "game", map[string]string{"README.md": "game\n"})

	svc.releases = &releases{}

	var failed *RepoFailed

	err := svc.Release(t.Context(), "alice/game")
	if !errors.As(err, &failed) || !errors.Is(err, release.ErrNoRelease) {
		t.Errorf("got %v, want the repository failed for declaring no release", err)
	}

	if err := svc.Release(t.Context(), "nothing"); err == nil || errors.As(err, &failed) {
		t.Errorf("got %v, want a refusal", err)
	}
}
