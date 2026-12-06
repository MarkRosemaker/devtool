package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/MarkRosemaker/devtool-engine/selfupdate"
	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/internal/newrepo"
	"github.com/MarkRosemaker/devtool/internal/run"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
)

// requestFlags collects every -request given, in order.
type requestFlags []string

func (r *requestFlags) String() string { return strings.Join(*r, " ") }

func (r *requestFlags) Set(s string) error {
	*r = append(*r, s)

	return nil
}

// newRepository starts an API library: devtool new go-api-libs/NAME
// -freepublicapis=ID -request URL [-request URL …], or, for an API
// freepublicapis.com does not list, -title and -description in place of
// -freepublicapis.
func newRepository(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(name+" new", flag.ContinueOnError)
	catalogID := fs.Int("freepublicapis", 0, "the API's ID in freepublicapis.com's catalog")
	title := fs.String("title", "", "for an API the catalog does not list: its name, such as \"LeetCode API\"")
	description := fs.String("description", "", "for an API the catalog does not list: what it offers")
	docs := fs.String("docs", "", "for an API the catalog does not list: where it is documented, optional")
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

	var docsURL *url.URL
	if *docs != "" {
		if docsURL, err = url.Parse(*docs); err != nil || docsURL.Host == "" {
			return fmt.Errorf("-docs %q is no URL", *docs)
		}
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	current := selfupdate.Version()
	events := emitter(false)

	dir, err := newrepo.New(ctx, newrepo.Config{
		Dir:         cwd,
		Owner:       owner,
		Name:        repoName,
		CatalogID:   *catalogID,
		Title:       *title,
		Description: *description,
		Docs:        docsURL,
		Requests:    requests,
		Token:       os.Getenv(run.TokenEnv),
		Commit:      *commit,
		Fetch:       maintain.FetchFreePublicAPI,
		Start: func(ctx context.Context, dir string, api freepublicapis.API) error {
			return local.Start(ctx, dir, api, local.Options{Private: true})
		},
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
