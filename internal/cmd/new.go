package cmd

import (
	"context"
	"errors"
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
	"github.com/spf13/cobra"
)

// runNewCmd starts a repository: devtool new OWNER/NAME, with --kind under
// MarkRosemaker. An API library is devtool new go-api-libs/NAME
// --freepublicapis=ID --request URL [--request URL …], or, for an API
// freepublicapis.com does not list, --title and --description in place of
// --freepublicapis.
func runNewCmd(cmd *cobra.Command, positional []string) error {
	ctx, f := cmd.Context(), cmd.Flags()

	kind, _ := f.GetString("kind")
	catalogID, _ := f.GetInt("freepublicapis")
	title, _ := f.GetString("title")
	description, _ := f.GetString("description")
	docs, _ := f.GetString("docs")
	requests, _ := f.GetStringArray("request")
	commit, _ := f.GetBool("commit")

	var err error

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
	if docs != "" {
		if docsURL, err = url.Parse(docs); err != nil || docsURL.Host == "" {
			return fmt.Errorf("--docs %q is no URL", docs)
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
		Kind:        maintain.Kind(kind),
		CatalogID:   catalogID,
		Title:       title,
		Description: description,
		Docs:        docsURL,
		Requests:    requests,
		Token:       os.Getenv(run.TokenEnv),
		Commit:      commit,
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
