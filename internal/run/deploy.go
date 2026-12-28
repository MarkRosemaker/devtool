package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/hugorepo"
)

const (
	// deployBranch is the branch a Fae Site is served from: its build, and
	// nothing else, in one commit.
	deployBranch = "deploy"

	// deployRef is the commit the clone last pushed to the deploy branch.
	deployRef = "refs/devtool/deploy"
)

// deployTask builds a Fae Site and publishes the build on its deploy branch,
// for a host to serve as it is: the host builds nothing, so the site is built
// with the Hugo its repository pins, not the host's. It is last, so a site
// whose templates or pages failed a check is never published, and the branch
// keeps the last build that passed.
func deployTask(repo *repository, hugo *hugorepo.Repository) engine.Task {
	return engine.Task{Name: "deploy the build", Short: "deploy", Run: func(ctx context.Context) error {
		if err := maintain.EnsureHugo(ctx, tools, repo.Fs()); err != nil {
			return err
		}

		tmp, err := os.MkdirTemp("", "devtool-deploy-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(tmp) }()

		public := filepath.Join(tmp, "public")
		if err := hugo.BuildSite(ctx, public); err != nil {
			return err
		}

		return publish(ctx, hugo, public, filepath.Join(tmp, "index"))
	}}
}

// publish makes the files of dir the whole of the deploy branch, as one
// commit with no parent, which replaces the branch's: a build's files change
// at every run, and their history would outgrow the site's own. It pushes
// nothing where the branch already holds these files.
//
// The commit is made with an index of its own, the file index, and dir as
// the work tree, so the checkout's files and index stay as they are.
func publish(ctx context.Context, checkout hugorepo.Checkout, dir, index string) error {
	git := func(args ...string) (string, error) {
		out, err := checkout.ExecCommand(ctx, "env", append([]string{"GIT_INDEX_FILE=" + index, "git"}, args...)...)
		return strings.TrimSpace(string(out)), err
	}

	// -f: a build may hold a file the site's or the machine's ignore rules name.
	if _, err := git("--work-tree="+dir, "add", "-A", "-f", "."); err != nil {
		return err
	}

	tree, err := git("write-tree")
	if err != nil {
		return err
	}

	if same, err := published(git, tree); err != nil || same {
		return err
	}

	commit, err := git("commit-tree", tree, "-m", "The site as built")
	if err != nil {
		return err
	}

	if _, err := git("push", "--force", "origin", commit+":refs/heads/"+deployBranch); err != nil {
		return err
	}

	_, err = git("update-ref", deployRef, commit)

	return err
}

// published reports whether the deploy branch on the remote is the commit
// the clone last pushed, and that commit holds tree.
func published(git func(...string) (string, error), tree string) (bool, error) {
	remote, err := git("ls-remote", "origin", "refs/heads/"+deployBranch)
	if err != nil {
		return false, err
	}

	hash, _, _ := strings.Cut(remote, "\t")
	if hash == "" {
		return false, nil
	}

	// A clone made anew has no such ref, and fails here.
	last, err := git("rev-parse", "-q", "--verify", deployRef)
	if err != nil || last != hash {
		return false, nil
	}

	lastTree, err := git("rev-parse", "-q", "--verify", deployRef+"^{tree}")

	return err == nil && lastTree == tree, nil
}
