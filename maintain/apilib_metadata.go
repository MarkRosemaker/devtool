package maintain

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/spf13/afero"
)

const (
	// maxDescription and maxTopic are GitHub's limits on a repository's
	// description and each of its topics; at most 11 topics stay within its
	// limit of 20.
	maxDescription = 350
	maxTopic       = 50

	// catalogFiller is a sentence the catalog adds to descriptions that says
	// nothing about the API.
	catalogFiller = "FreePublicAPIs now has a free public API!"
)

// apilibTopics are the topics every API library has, beside its own names.
var apilibTopics = []string{
	"go", "golang", "api", "openapi", "openapi3", "integration", "api-client", "api-library",
}

// fillGitHubMetadata gives an API library the description and topics its
// GitHub repository is given, from its catalog entry, where devtool.json has
// none: a value there is the owner's and stays.
func fillGitHubMetadata(fs afero.Fs, name string, api freepublicapis.API) error {
	def, _, err := LoadDefinition(fs)
	if err != nil {
		return err
	}

	next := def

	if next.Description == "" {
		next.Description = apilibDescription(api)
	}

	if len(next.Topics) == 0 {
		module, err := modulePath(fs)
		if err != nil {
			return err
		}

		next.Topics = apilibTopicsFor(name, packageName(module))
	}

	if next.equal(def) {
		return nil
	}

	return SaveDefinition(fs, next)
}

// apilibDescription is "Go library for the <title>.", then as many whole
// sentences of the catalog's description as fit within GitHub's limit.
func apilibDescription(api freepublicapis.API) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Go library for the %s.", strings.TrimSpace(api.Title))

	for _, s := range sentences(api.Description) {
		s = strings.TrimSpace(strings.TrimPrefix(s, "Description: "))
		if s == "" || s == catalogFiller {
			continue
		}

		if utf8.RuneCountInString(b.String())+1+utf8.RuneCountInString(s) > maxDescription {
			break
		}

		b.WriteByte(' ')
		b.WriteString(s)
	}

	return b.String()
}

// sentences splits text after each '.', '!' or '?' that ends the text or is
// followed by white space.
func sentences(text string) []string {
	var out []string

	start := 0

	for i, r := range text {
		if r != '.' && r != '!' && r != '?' {
			continue
		}

		next := i + utf8.RuneLen(r)
		if next < len(text) {
			if after, _ := utf8.DecodeRuneInString(text[next:]); !unicode.IsSpace(after) {
				continue
			}
		}

		out = append(out, strings.TrimSpace(text[start:next]))
		start = next
	}

	if rest := strings.TrimSpace(text[start:]); rest != "" {
		out = append(out, rest)
	}

	return out
}

// apilibTopicsFor are an API library's topics: its names, "<name>-api" and
// apilibTopics, made valid GitHub topics, sorted and without duplicates.
func apilibTopicsFor(name, pkg string) []string {
	var topics []string

	for _, t := range append([]string{name, pkg, name + "-api"}, apilibTopics...) {
		if t = topic(t); t != "" {
			topics = append(topics, t)
		}
	}

	slices.Sort(topics)
	topics = slices.Compact(topics)

	return topics
}

// topic makes s a GitHub topic, lower-case letters, digits and single
// hyphens, starting with a letter or digit, or "" where nothing of it is
// left or it is too long.
func topic(s string) string {
	var b strings.Builder

	for _, r := range strings.ToLower(s) {
		switch {
		case r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}

	t := strings.TrimRight(b.String(), "-")
	if len(t) > maxTopic {
		return ""
	}

	return t
}
