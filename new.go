package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/MarkRosemaker/devtool-engine/selfupdate"
	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/internal/newrepo"
	"github.com/MarkRosemaker/devtool/internal/run"
	"github.com/MarkRosemaker/devtool/maintain"
)

// requestFlags collects every -request given, in order.
type requestFlags []string

func (r *requestFlags) String() string { return strings.Join(*r, " ") }

func (r *requestFlags) Set(s string) error {
	*r = append(*r, s)

	return nil
}

// newRepository starts an API library: devtool new go-api-libs/NAME
// -freepublicapis=ID -request URL [-request URL …].
func newRepository(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(name+" new", flag.ContinueOnError)
	catalogID := fs.Int("freepublicapis", 0, "the API's ID in freepublicapis.com's catalog")
	commit := fs.Bool("commit", false,
		"make the first commit, and push it where the repository was created on GitHub")

	var requests requestFlags
	fs.Var(&requests, "request", "a URL to send a GET to and record; give one per method")

	fs.Usage = func() { usage(fs.Output()) }

	positional, err := parseFlags(fs, args)
	if err != nil {
		return err
	}

	if len(positional) != 1 {
		return fmt.Errorf("%s new takes one OWNER/NAME, got %q", name, positional)
	}

	owner, repoName, ok := strings.Cut(positional[0], "/")
	if !ok {
		return fmt.Errorf(`invalid repository %q, want "owner/name"`, positional[0])
	}

	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	current := selfupdate.Version()
	events := emitter(false)

	dir, err := newrepo.New(ctx, newrepo.Config{
		Dir:       cwd,
		Owner:     owner,
		Name:      repoName,
		CatalogID: *catalogID,
		Requests:  requests,
		Token:     os.Getenv(run.TokenEnv),
		Commit:    *commit,
		Fetch:     maintain.FetchFreePublicAPI,
		Update: func(ctx context.Context, dir string) error {
			return local.Update(ctx, dir, local.Options{
				Holder:  licenseHolder,
				Private: true,
				Version: current,
				Tools:   maintain.NewSharedTools(maintain.SystemTools{}),
			}, events)
		},
		Out: os.Stdout,
	})
	if err != nil && dir != "" {
		return errors.Join(err, fmt.Errorf("%s is left as far as it got", dir))
	}

	return err
}
