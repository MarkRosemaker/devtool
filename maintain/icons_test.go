package maintain

import (
	"os"
	"slices"
	"testing"

	"github.com/spf13/afero"
)

const handRenderer = "// Draws frontend/'s icons from icon.svg, beside this file: make icons.\n"

// A web app with a mark gets the renderer beside its smoke test and a make
// icons that runs it; one without gets neither.
func TestIconsRendererAndTarget(t *testing.T) {
	for _, mark := range []bool{true, false} {
		repo := webappRepo(t, gardenDefinition)
		fs := repo.Fs()
		writeFile(t, fs, "main.go", "package main\n\nfunc main() {}\n")

		if mark {
			writeFile(t, fs, iconSource, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"></svg>`)
		}

		runSmoke(t, repo)

		has, err := afero.Exists(fs, "smoke/icons.cjs")
		if err != nil {
			t.Fatal(err)
		}

		if has != mark {
			t.Errorf("with a mark %v: smoke/icons.cjs written %v", mark, has)
		} else if mark && readFile(t, fs, "smoke/icons.cjs") != string(iconRendererText) {
			t.Error("smoke/icons.cjs is not the renderer")
		}

		data, err := collectMakefileData(fs, "garden")
		if err != nil {
			t.Fatal(err)
		}

		i := slices.IndexFunc(data.Targets, func(target makeTarget) bool { return target.Name == iconsTarget })
		if (i >= 0) != mark {
			t.Errorf("with a mark %v: make icons generated %v", mark, i >= 0)
		} else if mark && !slices.Equal(data.Targets[i].Recipe, []string{"cd smoke && node icons.cjs"}) {
			t.Errorf("make icons runs %q", data.Targets[i].Recipe)
		}
	}
}

// The copies each app carried go where they are unchanged. One an app changed
// stays, and so does mk/icons.mk, whose target is what runs it.
func TestIconsRemovesTheHandCopies(t *testing.T) {
	for _, tc := range []struct {
		name               string
		renderer           string
		keepRenderer, keep bool
	}{
		{"unchanged", "", false, false},
		{"changed", handRenderer + "// shrunk about the waterline\n", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := webappRepo(t, gardenDefinition)
			fs := repo.Fs()

			writeFile(t, fs, iconSource, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"></svg>`)
			writeFile(t, fs, "mk/icons.mk", ".PHONY: icons\n\n# Draws frontend/'s icons again from icons/icon.svg, in the Chromium make tools installs.\nicons:\n\tnode icons/render.js\n")

			if tc.renderer != "" {
				writeFile(t, fs, "icons/render.js", tc.renderer)
			} else {
				hand, err := os.ReadFile("testdata/icons_render_hand.js")
				if err != nil {
					t.Fatal(err)
				}

				writeFile(t, fs, "icons/render.js", string(hand))
			}

			runSmoke(t, repo)

			for file, want := range map[string]bool{"icons/render.js": tc.keepRenderer, "mk/icons.mk": tc.keep, iconSource: true} {
				if got, err := afero.Exists(fs, file); err != nil {
					t.Fatal(err)
				} else if got != want {
					t.Errorf("%s kept %v, want %v", file, got, want)
				}
			}
		})
	}
}
