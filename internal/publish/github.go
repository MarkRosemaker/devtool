package publish

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/go-github/v80/github"
)

// GitHub is the [Host] a library is kept on.
type GitHub struct{ Client *github.Client }

// NewGitHub is GitHub reached with token.
func NewGitHub(token string) GitHub {
	return GitHub{Client: github.NewClient(nil).WithAuthToken(token)}
}

// Private reports whether owner/name is private, and its description.
func (g GitHub) Private(ctx context.Context, owner, name string) (bool, string, error) {
	repo, _, err := g.Client.Repositories.Get(ctx, owner, name)
	if err != nil {
		return false, "", err
	}

	return repo.GetPrivate(), repo.GetDescription(), nil
}

// File is path on owner/name's default branch.
func (g GitHub) File(ctx context.Context, owner, name, path string) ([]byte, error) {
	file, _, res, err := g.Client.Repositories.GetContents(ctx, owner, name, path, nil)
	if res != nil && res.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}

	if file == nil {
		return nil, errors.New(path + " is a directory")
	}

	content, err := file.GetContent()
	if err != nil {
		return nil, err
	}

	return []byte(content), nil
}

// MakePublic makes owner/name public.
func (g GitHub) MakePublic(ctx context.Context, owner, name string) error {
	_, _, err := g.Client.Repositories.Edit(ctx, owner, name, &github.Repository{Private: new(false)})

	return err
}
