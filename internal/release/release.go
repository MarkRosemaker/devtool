// Package release builds a repository's default branch and publishes it as a
// GitHub release, as its devtool.json declares: "devtool release".
package release

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/MarkRosemaker/devtool-engine/event"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/afero"
)

// ErrNoRelease is a repository whose devtool.json declares no release.
var ErrNoRelease = errors.New(`devtool.json declares no "release"`)

// Repo is the checkout a release is built from, on its default branch as the
// remote has it.
type Repo interface {
	Owner() string
	Name() string
	String() string
	Fs() afero.Fs
	ExecCommand(ctx context.Context, name string, args ...string) ([]byte, error)
}

// Published is a release that is out: its tag, the commit it was made of and
// its address.
type Published struct {
	Tag, Commit, URL string
}

// Draft is a release not yet published.
type Draft struct {
	Tag, Commit, Notes string
}

// Host is where releases are published.
type Host interface {
	// Latest is the repository's latest published release, and false where
	// it has none.
	Latest(ctx context.Context, owner, name string) (Published, bool, error)

	// Create makes d a draft, which nobody asking for the latest release
	// sees, and returns its ID.
	Create(ctx context.Context, owner, name string, d Draft) (int64, error)

	// Upload adds the size bytes of r to the draft as asset.
	Upload(ctx context.Context, owner, name string, id int64, asset string, r io.Reader, size int64) error

	// Publish makes the draft the latest release, and returns its address.
	Publish(ctx context.Context, owner, name string, id int64) (string, error)

	// Delete removes a draft that could not be finished.
	Delete(ctx context.Context, owner, name string, id int64) error
}

// The steps of a release, as a report shows them.
const (
	stepBuild   = "build"
	stepPublish = "publish"
)

// Do builds repo and publishes it on host, reporting
// to events as a run reports a repository: the steps, what was released,
// then its outcome. A failure is returned as well as reported.
func Do(ctx context.Context, repo Repo, host Host, tools Tools, events event.Emitter) error {
	key := repo.String()

	event.Emit(events, event.Event{Kind: event.RepoStart, Repo: key})

	pub, err := do(ctx, repo, host, tools, events)

	done := event.Event{Kind: event.RepoDone, Repo: key}
	if err != nil {
		done.Err = err.Error()
	} else {
		event.Emit(events, event.Event{Kind: event.Released, Repo: key, Tag: pub.Tag, Release: pub.URL})
	}

	event.Emit(events, done)

	return err
}

func do(ctx context.Context, repo Repo, host Host, tools Tools, events event.Emitter) (Published, error) {
	def, _, err := maintain.LoadDefinition(repo.Fs())
	if err != nil {
		return Published{}, err
	}

	rel := def.Release
	if rel == nil {
		return Published{}, ErrNoRelease
	}

	if err := valid(rel); err != nil {
		return Published{}, err
	}

	commit, err := git(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return Published{}, err
	}

	count, err := git(ctx, repo, "rev-list", "--count", "HEAD")
	if err != nil {
		return Published{}, err
	}

	version := rel.Version + "." + count
	tag := "v" + version

	latest, found, err := host.Latest(ctx, repo.Owner(), repo.Name())
	if err != nil {
		return Published{}, fmt.Errorf("reading the latest release: %w", err)
	}

	if found && latest.Commit == commit {
		return Published{}, fmt.Errorf("nothing to release: %s is of the default branch as it stands (%s)", latest.Tag, latest.URL)
	}

	var (
		notes  string
		assets map[string]string
	)

	err = step(ctx, events, repo.String(), stepBuild, 1, func(ctx context.Context) error {
		if rel.Android != nil {
			dir, err := git(ctx, repo, "rev-parse", "--show-toplevel")
			if err != nil {
				return err
			}

			assets, err = buildAndroid(ctx, tools, dir, repo.Name(), rel.Android, count, version)
			if err != nil {
				return err
			}
		} else if assets, err = makeRelease(ctx, repo, rel, count, version); err != nil {
			return err
		}

		notes, err = changes(ctx, repo, latest, found)

		return err
	})
	if err != nil {
		return Published{}, err
	}

	var url string

	err = step(ctx, events, repo.String(), stepPublish, 2, func(ctx context.Context) error {
		url, err = publish(ctx, repo, host, assets, Draft{Tag: tag, Commit: commit, Notes: notes})

		return err
	})
	if err != nil {
		return Published{}, err
	}

	return Published{Tag: tag, Commit: commit, URL: url}, nil
}

// makeRelease builds the release with the make target, and returns its assets.
func makeRelease(ctx context.Context, repo Repo, rel *maintain.Release, code, version string) (map[string]string, error) {
	// An asset an earlier build left would pass for this one's.
	for _, name := range names(rel.Assets) {
		if err := repo.Fs().Remove(rel.Assets[name]); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}

	out, err := repo.ExecCommand(ctx, "make", rel.Make, "VERSION_CODE="+code, "VERSION_NAME="+version)
	if err != nil {
		return nil, fmt.Errorf("make %s: %w\n%s", rel.Make, err, tail(out))
	}

	for _, name := range names(rel.Assets) {
		if _, err := repo.Fs().Stat(rel.Assets[name]); err != nil {
			return nil, fmt.Errorf("make %s wrote no %s: %w", rel.Make, rel.Assets[name], err)
		}
	}

	return rel.Assets, nil
}

// valid refuses a release that could not be built or found.
func valid(rel *maintain.Release) error {
	switch {
	case rel.Version == "":
		return errors.New(`the release in devtool.json names no "version"`)
	case rel.Android != nil && (rel.Make != "" || len(rel.Assets) > 0):
		return errors.New(`the release in devtool.json names "android" beside "make" or "assets": an Android release is built by devtool and published as <repository>.apk`)
	case rel.Android != nil && (rel.Android.Package == "" || rel.Android.JavaPkg == ""):
		return errors.New(`the release's "android" in devtool.json names no "package" or no "javapkg"`)
	case rel.Android != nil:
		return nil
	case rel.Make == "":
		return errors.New(`the release in devtool.json names neither a "make" target nor "android"`)
	case len(rel.Assets) == 0:
		return errors.New(`the release in devtool.json names no "assets"`)
	}

	return nil
}

// publish makes the release a draft, uploads its assets and publishes it, so
// that the latest release is never one without them. A draft that could not
// be finished is deleted.
func publish(ctx context.Context, repo Repo, host Host, assets map[string]string, d Draft) (string, error) {
	id, err := host.Create(ctx, repo.Owner(), repo.Name(), d)
	if err != nil {
		return "", fmt.Errorf("creating release %s: %w", d.Tag, err)
	}

	url, err := finish(ctx, repo, host, assets, id)
	if err != nil {
		if derr := host.Delete(context.WithoutCancel(ctx), repo.Owner(), repo.Name(), id); derr != nil {
			err = errors.Join(err, fmt.Errorf("deleting the draft of %s: %w", d.Tag, derr))
		}

		return "", err
	}

	return url, nil
}

func finish(ctx context.Context, repo Repo, host Host, assets map[string]string, id int64) (string, error) {
	for _, name := range names(assets) {
		if err := upload(ctx, repo, host, id, name, assets[name]); err != nil {
			return "", err
		}
	}

	url, err := host.Publish(ctx, repo.Owner(), repo.Name(), id)
	if err != nil {
		return "", fmt.Errorf("publishing the release: %w", err)
	}

	return url, nil
}

func upload(ctx context.Context, repo Repo, host Host, id int64, name, path string) error {
	f, err := repo.Fs().Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}

	if err := host.Upload(ctx, repo.Owner(), repo.Name(), id, name, f, info.Size()); err != nil {
		return fmt.Errorf("uploading %s: %w", name, err)
	}

	return nil
}

// changes is what the release notes say: the commits since the latest
// release, or that it is the first.
func changes(ctx context.Context, repo Repo, latest Published, found bool) (string, error) {
	if !found {
		return "The first release.", nil
	}

	log, err := git(ctx, repo, "log", "--format=- %s", latest.Commit+"..HEAD")
	if err != nil {
		return "", err
	}

	return "Since " + latest.Tag + ":\n\n" + log, nil
}

// step runs a step of the release, bracketed as a run brackets a task.
func step(ctx context.Context, events event.Emitter, repo, name string, index int, run func(context.Context) error) error {
	event.Emit(events, event.Event{Kind: event.TaskStart, Repo: repo, Task: name, TaskIndex: index, TaskCount: 2})

	err := run(ctx)

	done := event.Event{Kind: event.TaskDone, Repo: repo, Task: name, TaskIndex: index, TaskCount: 2}
	if err != nil {
		done.Err = err.Error()
	}

	event.Emit(events, done)

	return err
}

// git runs git in the checkout and returns what it wrote, trimmed.
func git(ctx context.Context, repo Repo, args ...string) (string, error) {
	out, err := repo.ExecCommand(ctx, "git", args...)
	if err != nil {
		return "", fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, tail(out))
	}

	s := strings.TrimSpace(string(out))
	if args[0] == "rev-list" {
		if _, err := strconv.Atoi(s); err != nil {
			return "", fmt.Errorf("git %s gave %q, no count", strings.Join(args, " "), s)
		}
	}

	return s, nil
}

// names is the assets' names, in order.
func names(assets map[string]string) []string { return slices.Sorted(maps.Keys(assets)) }

// tail is the end of a command's output, enough to say why it failed.
func tail(out []byte) string {
	const most = 4 << 10

	if len(out) > most {
		out = out[len(out)-most:]
	}

	return strings.TrimSpace(string(out))
}
