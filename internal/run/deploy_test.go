package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/spf13/afero"
)

// dirCheckout is a checkout in a folder of the machine, running commands there.
type dirCheckout struct {
	afero.Fs

	dir string
}

func (c dirCheckout) ExecCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = c.dir

	return cmd.CombinedOutput()
}

// gitIn runs git in dir and returns what it printed.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}

	return strings.TrimSpace(string(out))
}

// deployFixture is a remote and a clone of it with one commit on main, and a
// folder to publish. The machine's git configuration is left out.
func deployFixture(t *testing.T) (remote string, clone dirCheckout, public string) {
	t.Helper()

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	base := t.TempDir()
	remote = filepath.Join(base, "remote.git")
	gitIn(t, base, "init", "-q", "--bare", remote)

	clone = newClone(t, remote, filepath.Join(base, "clone"))

	if err := os.WriteFile(filepath.Join(clone.dir, "page.md"), []byte("a page"), 0o644); err != nil {
		t.Fatal(err)
	}

	gitIn(t, clone.dir, "add", ".")
	gitIn(t, clone.dir, "commit", "-q", "-m", "a page")
	gitIn(t, clone.dir, "push", "-q", "origin", "main")

	public = filepath.Join(base, "public")
	write(t, public, "index.html", "home")
	write(t, public, "css/site.css", "a{}")

	return remote, clone, public
}

// newClone is an empty repository at dir whose origin is remote.
func newClone(t *testing.T, remote, dir string) dirCheckout {
	t.Helper()

	gitIn(t, filepath.Dir(dir), "init", "-q", "-b", "main", dir)
	gitIn(t, dir, "config", "user.name", "Run")
	gitIn(t, dir, "config", "user.email", "run@example.com")
	gitIn(t, dir, "config", "commit.gpgsign", "false")
	gitIn(t, dir, "remote", "add", "origin", remote)

	return dirCheckout{Fs: afero.NewBasePathFs(afero.NewOsFs(), dir), dir: dir}
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// deployed is the deploy branch on the remote: its commit, how many commits
// it holds, and its files.
func deployed(t *testing.T, remote string) (commit, count, files string) {
	t.Helper()

	return gitIn(t, remote, "rev-parse", "refs/heads/"+deployBranch),
		gitIn(t, remote, "rev-list", "--count", "refs/heads/"+deployBranch),
		gitIn(t, remote, "ls-tree", "-r", "--name-only", "refs/heads/"+deployBranch)
}

func publishNow(t *testing.T, clone dirCheckout, public string) {
	t.Helper()

	if err := publish(t.Context(), clone, public, filepath.Join(t.TempDir(), "index")); err != nil {
		t.Fatal(err)
	}
}

// TestPublish: the deploy branch holds the folder's files and nothing of the
// repository's, in one commit however often it is published, and the
// checkout is left as it was.
func TestPublish(t *testing.T) {
	remote, clone, public := deployFixture(t)

	// A file the checkout's ignore rules name is published all the same.
	write(t, clone.dir, ".git/info/exclude", "*.css\n")

	publishNow(t, clone, public)

	first, count, files := deployed(t, remote)
	if count != "1" || files != "css/site.css\nindex.html" {
		t.Errorf("the branch holds %s commits with %q, want one with the folder's two files", count, files)
	}

	if status := gitIn(t, clone.dir, "status", "--porcelain"); status != "" {
		t.Errorf("publishing changed the checkout: %q", status)
	}

	if staged := gitIn(t, clone.dir, "ls-files"); staged != "page.md" {
		t.Errorf("the checkout's index holds %q, want its own page alone", staged)
	}

	// The same files again: nothing is pushed, so a remote that refuses every push refuses none.
	hook := filepath.Join(remote, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// A commit made now would be another, by its date.
	t.Setenv("GIT_COMMITTER_DATE", "2030-01-01T00:00:00Z")

	publishNow(t, clone, public)

	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}

	// A file changed, one gone, one new: a new commit that replaces the first.
	write(t, public, "index.html", "home, rebuilt")
	write(t, public, "about/index.html", "about")

	if err := os.Remove(filepath.Join(public, "css/site.css")); err != nil {
		t.Fatal(err)
	}

	publishNow(t, clone, public)

	second, count, files := deployed(t, remote)
	if second == first || count != "1" || files != "about/index.html\nindex.html" {
		t.Errorf("the branch holds %s commits with %q at %s, want one new commit with the two files of the new build",
			count, files, second)
	}

	if page := gitIn(t, remote, "show", "refs/heads/"+deployBranch+":index.html"); page != "home, rebuilt" {
		t.Errorf("the branch's home page is %q", page)
	}

	if main := gitIn(t, remote, "ls-tree", "-r", "--name-only", "refs/heads/main"); main != "page.md" {
		t.Errorf("main holds %q, want it untouched", main)
	}
}

// TestPublishAgainWhereTheBranchIsNotOurs: the build is pushed although it
// has not changed where the branch on the remote is not the commit this
// clone pushed, whether another moved it or the clone is a new one.
func TestPublishAgainWhereTheBranchIsNotOurs(t *testing.T) {
	remote, clone, public := deployFixture(t)

	publishNow(t, clone, public)

	ours, _, _ := deployed(t, remote)

	// Another clone publishes something else.
	other := newClone(t, remote, filepath.Join(t.TempDir(), "other"))
	elsewhere := filepath.Join(t.TempDir(), "public")
	write(t, elsewhere, "index.html", "someone else's")
	publishNow(t, other, elsewhere)

	if theirs, _, _ := deployed(t, remote); theirs == ours {
		t.Fatal("the other clone published nothing")
	}

	publishNow(t, clone, public)

	if _, count, files := deployed(t, remote); count != "1" || files != "css/site.css\nindex.html" {
		t.Errorf("the branch holds %s commits with %q, want our build back", count, files)
	}

	// A clone made anew knows of no commit it pushed, so it pushes, and then knows.
	fresh := newClone(t, remote, filepath.Join(t.TempDir(), "fresh"))

	publishNow(t, fresh, public)

	after, _, files := deployed(t, remote)
	if pushed := gitIn(t, fresh.dir, "rev-parse", deployRef); pushed != after || files != "css/site.css\nindex.html" {
		t.Errorf("a new clone recorded %s as pushed with the branch at %s holding %q, want its own push of the same files", pushed, after, files)
	}
}

// TestPublishFailsWhereThePushIsRefused: a remote that cannot be reached
// fails the task, and no commit is recorded as pushed.
func TestPublishFailsWhereThePushIsRefused(t *testing.T) {
	_, clone, public := deployFixture(t)

	gitIn(t, clone.dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "nowhere.git"))

	if err := publish(t.Context(), clone, public, filepath.Join(t.TempDir(), "index")); err == nil {
		t.Fatal("published to a remote that is not there")
	}

	cmd := exec.CommandContext(t.Context(), "git", "rev-parse", "-q", "--verify", deployRef)
	cmd.Dir = clone.dir

	if out, err := cmd.CombinedOutput(); err == nil {
		t.Errorf("recorded %s as pushed", out)
	}
}

// fakeSiteHugo stands in for a Hugo build of a site: it writes a home page
// into --destination, or fails where the site has a page named broken.md.
const fakeSiteHugo = `#!/bin/sh
src=
dest=
while [ $# -gt 0 ]; do
	case "$1" in
	--source) src=$2; shift ;;
	--destination) dest=$2; shift ;;
	esac
	shift
done
[ -f "$src/content/broken.md" ] && { echo 'ERROR a page does not render'; exit 1; }
mkdir -p "$dest"
echo home > "$dest/index.html"
`

// TestAFaeSiteIsDeployed: the last task of a Fae Site's sequence builds it
// with Hugo installed first and publishes the build on the deploy branch;
// a site that does not build is not published, and fails the task.
func TestAFaeSiteIsDeployed(t *testing.T) {
	ops := &fakeHugo{}
	withTools(t, ops)

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "hugo"), []byte(fakeSiteHugo), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	remote := filepath.Join(t.TempDir(), "remote.git")
	gitIn(t, filepath.Dir(remote), "init", "-q", "--bare", remote)

	src := newFakeSource(t)
	site := hugoModule("site")
	site["config.yaml"] = "notion:\n  websiteID: 39d500be-f236-4c5b-b786-4540e1843b9d\n"
	dir := src.add("alice", "site", site)

	gitIn(t, dir, "config", "user.name", "Run")
	gitIn(t, dir, "config", "user.email", "run@example.com")
	gitIn(t, dir, "config", "commit.gpgsign", "false")
	gitIn(t, dir, "remote", "remove", "origin")
	gitIn(t, dir, "remote", "add", "origin", remote)

	repo := opened(t, src, "site")
	deploy := taskNamed(t, repo.sequence("v1.0.0", config.Clean{})(&engine.Runner{}, nil, engine.Spec{}), "deploy the build")

	if err := deploy.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, count, files := deployed(t, remote); count != "1" || files != "index.html" {
		t.Errorf("the branch holds %s commits with %q, want the build's home page in one", count, files)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}

	if status := gitIn(t, dir, "status", "--porcelain"); status != "" {
		t.Errorf("the deploy changed the checkout: %q", status)
	}

	// A site that no longer builds keeps the build it had.
	before, _, _ := deployed(t, remote)

	write(t, dir, "content/broken.md", "broken")

	if err := deploy.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "a page does not render") {
		t.Errorf("got %v, want the build's error", err)
	}

	if after, _, _ := deployed(t, remote); after != before {
		t.Errorf("a site that does not build was published: %s after %s", after, before)
	}
}
