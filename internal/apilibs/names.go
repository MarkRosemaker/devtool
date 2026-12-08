package apilibs

import (
	"encoding/json/v2"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// PathName is a name in a specification that reads as made from where a schema is rather than from what it holds,
// and why.
type PathName struct {
	// Kind is "schema" or "response", the components the name is a key of.
	Kind   string
	Name   string
	Reason string
}

// okWord is the word openapi-flatten names a success response with, as ListUserOk, and what is in it, as
// ListUserOkItem.
var okWord = regexp.MustCompile(`Ok(?:$|[A-Z])`)

// PathNames are the names of the components of the OpenAPI document spec, in the order of their kinds and then of
// the names, that a reviewer should rename after what they hold:
//
//   - a response's name, or one of what is in it, as ListUserOk and ListUserOkItem;
//   - a name that says a word twice in a row, as ItemListElementItemItem;
//   - a name that goes on after an Item, as StatStatusPairsItemStat, the schema of a member of an array's item.
func PathNames(spec []byte) ([]PathName, error) {
	var doc struct {
		Components struct {
			Schemas   map[string]any `json:"schemas"`
			Responses map[string]any `json:"responses"`
		} `json:"components"`
	}

	if err := json.Unmarshal(spec, &doc, json.RejectUnknownMembers(false)); err != nil {
		return nil, err
	}

	var found []PathName

	for _, kind := range []struct {
		name  string
		names map[string]any
	}{{"schema", doc.Components.Schemas}, {"response", doc.Components.Responses}} {
		for _, name := range slices.Sorted(maps.Keys(kind.names)) {
			if reason := pathReason(name); reason != "" {
				found = append(found, PathName{Kind: kind.name, Name: name, Reason: reason})
			}
		}
	}

	return found, nil
}

// pathReason is why name reads as made from a path, or "" if it does not.
func pathReason(name string) string {
	words := camelWords(name)

	switch {
	case okWord.MatchString(name):
		return "named after a response, not what it holds"
	case repeatsWord(words):
		return "says a word twice in a row"
	case itemThenMore(words):
		return "goes on after an Item, a member of an array's item"
	default:
		return ""
	}
}

func repeatsWord(words []string) bool {
	for i := 1; i < len(words); i++ {
		if words[i] == words[i-1] {
			return true
		}
	}

	return false
}

// itemThenMore reports whether an Item that is not the first word has more words after it.
func itemThenMore(words []string) bool {
	for i := 1; i < len(words)-1; i++ {
		if words[i] == "Item" {
			return true
		}
	}

	return false
}

// camelWords are the words of the PascalCase name, an acronym one word, as APIHome is API and Home.
func camelWords(name string) []string {
	var words []string

	runes := []rune(name)
	start := 0

	for i := 1; i < len(runes); i++ {
		upper, prevUpper := unicode.IsUpper(runes[i]), unicode.IsUpper(runes[i-1])
		nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])

		if upper && (!prevUpper || nextLower) || unicode.IsDigit(runes[i]) != unicode.IsDigit(runes[i-1]) {
			words = append(words, string(runes[start:i]))
			start = i
		}
	}

	return append(words, strings.TrimSpace(string(runes[start:])))
}
