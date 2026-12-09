package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/MarkRosemaker/devtool/internal/publish"
)

func TestReport(t *testing.T) {
	res := publish.Result{
		Repo: "https://github.com/go-api-libs/gamerpower",
		Spec: "https://github.com/go-api-libs/gamerpower/blob/main/api/openapi.json",
		Post: "🎮 GamerPower for Go\n",
	}

	for _, c := range []struct {
		tool, want string
	}{
		{"pbcopy", "It is on the clipboard (pbcopy), and here:"},
		// A server has no clipboard: the post is printed all the same.
		{"", "Copy it from here:"},
	} {
		var out bytes.Buffer

		copied := ""
		copyTo := func(_ context.Context, text string) string { copied = text; return c.tool }

		if err := report(t.Context(), &out, "go-api-libs/gamerpower", res, copyTo); err != nil {
			t.Fatal(err)
		}

		for _, want := range []string{
			"go-api-libs/gamerpower is public now: https://github.com/go-api-libs/gamerpower",
			"Go API Library  https://github.com/go-api-libs/gamerpower\n",
			"OpenAPI         https://github.com/go-api-libs/gamerpower/blob/main/api/openapi.json\n",
			c.want,
			res.Post,
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%q: the report lacks %q:\n%s", c.tool, want, out.String())
			}
		}

		if copied != res.Post {
			t.Errorf("copied %q, want the post", copied)
		}
	}

	var out bytes.Buffer

	res.WasPublic = true
	if err := report(t.Context(), &out, "go-api-libs/gamerpower", res, func(context.Context, string) string { return "" }); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), "was public already") {
		t.Errorf("the report of a public library:\n%s", out.String())
	}
}

func TestPublishNeedsAToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")

	err := dispatch(t.Context(), []string{"publish", "go-api-libs/gamerpower"})
	if err == nil || !strings.Contains(err.Error(), "is not set") {
		t.Errorf("err = %v, want it to say the token is not set", err)
	}
}
