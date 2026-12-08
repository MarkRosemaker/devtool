// Package apilibs helps start and keep many API libraries at once: which of freepublicapis.com's APIs to start one
// for, which names in a library's specification a reviewer should rename, and what a change to a tool does to every
// library before it merges.
package apilibs

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
)

// Filter is what an API must be to be a candidate.
type Filter struct {
	// MinHealth is the least health, in percent, and MaxMethods the most methods, a candidate has; one without a
	// method the catalog counts is none.
	MinHealth, MaxMethods int
	// Have reports whether a library is started for the API with the catalog ID id already.
	Have func(id int) bool
	// Limit is how many candidates there are at most; 0 is no limit.
	Limit int
}

// Candidates are the APIs of apis that f lets through, best first: the healthiest, then the most popular, then the
// one of the fewest methods, as a library of few is quickest to start and to review.
func Candidates(apis []freepublicapis.ListedAPI, f Filter) []freepublicapis.ListedAPI {
	var out []freepublicapis.ListedAPI

	for _, api := range apis {
		if api.Health < f.MinHealth || api.Methods < 1 || api.Methods > f.MaxMethods || f.Have != nil && f.Have(api.ID) {
			continue
		}

		out = append(out, api)
	}

	slices.SortStableFunc(out, func(a, b freepublicapis.ListedAPI) int {
		return cmp.Or(cmp.Compare(b.Health, a.Health), cmp.Compare(b.Popularity, a.Popularity),
			cmp.Compare(a.Methods, b.Methods), cmp.Compare(a.ID, b.ID))
	})

	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}

	return out
}

// StartedIDs are the catalog IDs of the libraries cloned in dir, as each one's freepublicapis.json says; a library
// started without a catalog entry has none.
func StartedIDs(dir string) (map[int]bool, error) {
	ids := map[int]bool{}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}

		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "freepublicapis.json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}

		var entry struct {
			ID int `json:"id"`
		}

		if err := json.Unmarshal(b, &entry, json.RejectUnknownMembers(false)); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(e.Name(), "freepublicapis.json"), err)
		}

		ids[entry.ID] = true
	}

	return ids, nil
}

// RepoName is a repository name for the API titled title, as devtool new takes one: lower-case words of letters and
// digits joined by dashes, less a last word "api", as the GamerPower API is gamerpower and the Open Library API
// open-library.
func RepoName(title string) string {
	var words []string

	for _, w := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) || r > unicode.MaxASCII
	}) {
		words = append(words, w)
	}

	if len(words) > 1 && words[len(words)-1] == "api" {
		words = words[:len(words)-1]
	}

	return strings.Join(words, "-")
}
