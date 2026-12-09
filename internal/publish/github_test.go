package publish

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/go-github/v80/github"
)

// TestGitHub drives the adapter against a stand-in for GitHub's API: the
// repository's visibility, a file and a missing one, and the edit that makes
// it public.
func TestGitHub(t *testing.T) {
	var edited map[string]any

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/go-api-libs/gamerpower", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"private": true, "description": "Free games."}`))
	})
	mux.HandleFunc("GET /repos/go-api-libs/gamerpower/contents/devtool.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"type": "file", "encoding": "base64", "content": "` +
			base64.StdEncoding.EncodeToString([]byte(`{"kind": "apilib"}`)) + `"}`))
	})
	mux.HandleFunc("GET /repos/go-api-libs/gamerpower/contents/freepublicapis.json", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message": "Not Found"}`, http.StatusNotFound)
	})
	mux.HandleFunc("PATCH /repos/go-api-libs/gamerpower", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&edited); err != nil {
			t.Error(err)
		}

		_, _ = w.Write([]byte(`{"private": false}`))
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := github.NewClient(srv.Client())
	client.BaseURL, _ = url.Parse(srv.URL + "/")
	g := GitHub{Client: client}

	private, description, err := g.Private(t.Context(), "go-api-libs", "gamerpower")
	if err != nil || !private || description != "Free games." {
		t.Errorf("Private = %v, %q, %v", private, description, err)
	}

	if b, err := g.File(t.Context(), "go-api-libs", "gamerpower", "devtool.json"); err != nil || string(b) != `{"kind": "apilib"}` {
		t.Errorf("File = %q, %v", b, err)
	}

	if _, err := g.File(t.Context(), "go-api-libs", "gamerpower", "freepublicapis.json"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing file: %v, want ErrNotFound", err)
	}

	if err := g.MakePublic(t.Context(), "go-api-libs", "gamerpower"); err != nil {
		t.Fatal(err)
	}

	if len(edited) != 1 || edited["private"] != false {
		t.Errorf("the edit sent %v, want private false and nothing else", edited)
	}
}
