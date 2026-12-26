package maintain

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/spf13/afero"
)

// fakeHugoUpdater records the updates asked of it, and fails those its
// errors name.
type fakeHugoUpdater struct {
	calls  []string
	errors map[string]error
}

func (f *fakeHugoUpdater) UpdateDependencies(context.Context) error {
	f.calls = append(f.calls, "dependencies")
	return f.errors["dependencies"]
}

func (f *fakeHugoUpdater) UpdateGoogleFont(_ context.Context, family string) error {
	f.calls = append(f.calls, "font "+family)
	return f.errors["font"]
}

// TestUpdateHugoDependencies: the modules move, then the font a definition
// names, and a failure of either fails the update.
func TestUpdateHugoDependencies(t *testing.T) {
	broken := errors.New("broken")

	for _, tc := range []struct {
		name, def string
		errors    map[string]error
		calls     []string
		err       error
	}{
		{name: "no definition", calls: []string{"dependencies"}},
		{name: "no font", def: `{"kind": "hugo"}`, calls: []string{"dependencies"}},
		{name: "a font", def: `{"kind": "hugo", "googleFont": "PT Sans"}`, calls: []string{"dependencies", "font PT Sans"}},
		{
			name: "modules failing", def: `{"kind": "hugo", "googleFont": "PT Sans"}`,
			errors: map[string]error{"dependencies": broken}, calls: []string{"dependencies"}, err: broken,
		},
		{
			name: "the font failing", def: `{"kind": "hugo", "googleFont": "PT Sans"}`,
			errors: map[string]error{"font": broken}, calls: []string{"dependencies", "font PT Sans"}, err: broken,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			if tc.def != "" {
				writeFile(t, fs, DefinitionPath, tc.def)
			}

			hugo := &fakeHugoUpdater{errors: tc.errors}

			if err := UpdateHugoDependencies(t.Context(), fs, hugo); !errors.Is(err, tc.err) {
				t.Errorf("err = %v, want %v", err, tc.err)
			}

			if !slices.Equal(hugo.calls, tc.calls) {
				t.Errorf("updated %q, want %q", hugo.calls, tc.calls)
			}
		})
	}

	// A definition devtool refuses stops the update before the font.
	fs := afero.NewMemMapFs()
	writeFile(t, fs, DefinitionPath, `{"kind": "library", "googleFont": "PT Sans"}`)

	hugo := &fakeHugoUpdater{}
	if err := UpdateHugoDependencies(t.Context(), fs, hugo); err == nil || !slices.Equal(hugo.calls, []string{"dependencies"}) {
		t.Errorf("a refused definition: err %v, updated %q", err, hugo.calls)
	}
}
