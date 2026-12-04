package maintain

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/spf13/afero"
)

// ErrOldRecordings is a repository still holding go-vcr cassettes, which
// nothing reads any more: the calls an API library records are in
// api/interactions.json.
var ErrOldRecordings = errors.New("recordings in go-vcr's format")

// cassetteHead is how a go-vcr cassette starts: a version, then its
// interactions.
var cassetteHead = regexp.MustCompile(`\A(?:---\n)?version: \d+\ninteractions:`)

// skipped are the directories nobody's recordings are in.
var skipped = map[string]bool{".git": true, "vendor": true, "node_modules": true}

// checkOldRecordings refuses a repository with a go-vcr cassette in it, since
// make generate would build the specification without the calls it records.
func checkOldRecordings(fsys afero.Fs) error {
	var found []string

	err := afero.Walk(fsys, ".", func(p string, info fs.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case info.IsDir():
			if skipped[info.Name()] {
				return fs.SkipDir
			}

			return nil
		case path.Ext(p) != ".yaml" && path.Ext(p) != ".yml":
			return nil
		}

		ok, err := isCassette(fsys, p)
		if ok {
			found = append(found, p)
		}

		return err
	})
	if err != nil {
		return err
	}

	if len(found) == 0 {
		return nil
	}

	return fmt.Errorf("%w in %s: move each call into api/interactions.json, "+
		"delete the cassettes and run make generate", ErrOldRecordings, strings.Join(found, ", "))
}

func isCassette(fsys afero.Fs, p string) (bool, error) {
	f, err := fsys.Open(p)
	if err != nil {
		return false, err
	}
	defer f.Close() //nolint:errcheck

	head, err := bufio.NewReader(f).Peek(64)
	if err != nil && len(head) == 0 {
		return false, nil
	}

	return cassetteHead.Match(bytes.ReplaceAll(head, []byte("\r\n"), []byte("\n"))), nil
}
