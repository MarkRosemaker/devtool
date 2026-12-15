package hugorepo

import (
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// Dependencies returns the modules go.mod requires, then the ones the Hugo
// configuration imports that go.mod does not require, which have no version.
//
// The two should agree. Where they do not, the configuration is what Hugo
// builds with, so a module it imports is a dependency all the same.
func (r Repository) Dependencies() ([]*modfile.Require, error) {
	f, err := parseGoMod(r, "go.mod")
	if err != nil {
		return nil, err
	}

	imports, err := r.Imports()
	if err != nil {
		return nil, err
	}

	required := map[string]bool{}
	for _, req := range f.Require {
		required[req.Mod.Path] = true
	}

	deps := f.Require

	for _, p := range imports {
		if !required[p] {
			deps = append(deps, &modfile.Require{Mod: module.Version{Path: p}})
		}
	}

	return deps, nil
}
