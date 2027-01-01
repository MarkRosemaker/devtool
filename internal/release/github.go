package release

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"

	"github.com/google/go-github/v80/github"
)

// GitHub is the [Host] releases are published on.
type GitHub struct{ Client *github.Client }

var _ Host = GitHub{}

// Latest is the latest published release, with the commit its tag points at.
func (g GitHub) Latest(ctx context.Context, owner, name string) (Published, bool, error) {
	rel, res, err := g.Client.Repositories.GetLatestRelease(ctx, owner, name)
	if res != nil && res.StatusCode == http.StatusNotFound {
		return Published{}, false, nil
	} else if err != nil {
		return Published{}, false, err
	}

	commit, _, err := g.Client.Repositories.GetCommitSHA1(ctx, owner, name, rel.GetTagName(), "")
	if err != nil {
		return Published{}, false, err
	}

	return Published{Tag: rel.GetTagName(), Commit: commit, URL: rel.GetHTMLURL()}, true, nil
}

// Create makes d a draft, tagged on its commit when it is published.
func (g GitHub) Create(ctx context.Context, owner, name string, d Draft) (int64, error) {
	rel, _, err := g.Client.Repositories.CreateRelease(ctx, owner, name, &github.RepositoryRelease{
		TagName:         new(d.Tag),
		TargetCommitish: new(d.Commit),
		Name:            new(d.Tag),
		Body:            new(d.Notes),
		Draft:           new(true),
	})
	if err != nil {
		return 0, err
	}

	return rel.GetID(), nil
}

// Upload adds the size bytes of r to the draft as asset. go-github uploads
// only an *os.File, so the request is built as it builds it.
func (g GitHub) Upload(ctx context.Context, owner, name string, id int64, asset string, r io.Reader, size int64) error {
	u := fmt.Sprintf("repos/%s/%s/releases/%d/assets?name=%s", owner, name, id, url.QueryEscape(asset))

	media := mime.TypeByExtension(path.Ext(asset))
	if media == "" {
		media = "application/octet-stream"
	}

	req, err := g.Client.NewUploadRequest(u, r, size, media)
	if err != nil {
		return err
	}

	_, err = g.Client.Do(ctx, req, new(github.ReleaseAsset))

	return err
}

// Publish makes the draft the latest release.
func (g GitHub) Publish(ctx context.Context, owner, name string, id int64) (string, error) {
	rel, _, err := g.Client.Repositories.EditRelease(ctx, owner, name, id, &github.RepositoryRelease{
		Draft:      new(false),
		MakeLatest: new("true"),
	})
	if err != nil {
		return "", err
	}

	return rel.GetHTMLURL(), nil
}

// Delete removes a draft.
func (g GitHub) Delete(ctx context.Context, owner, name string, id int64) error {
	_, err := g.Client.Repositories.DeleteRelease(ctx, owner, name, id)

	return err
}
