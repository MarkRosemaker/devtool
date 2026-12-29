package maintain

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"os"
	"path"

	"github.com/spf13/afero"
)

const (
	// iconSource is a web app's mark, the one file of its icons drawn by hand.
	iconSource = "icons/icon.svg"

	// iconRenderer is where devtool writes the script that draws frontend/'s
	// icons from iconSource, beside the smoke test, whose Playwright it uses.
	// A .cjs, as the smoke test's package.json may make a .js an ES module.
	iconRenderer = "icons.cjs"

	// iconsTarget is the make target that runs it.
	iconsTarget = "icons"
)

//go:embed icons_render.js
var iconRendererText []byte

// handIconCopies are what each app carried before devtool wrote the renderer,
// by their SHA-256: icons/render.js and mk/icons.mk, copied from app to app
// unchanged. A copy is removed only while it is exactly that, so one an app
// has changed, such as to shrink its maskable icon about another point, is
// left for a person to move into icons/icon.svg.
var handIconCopies = map[string]string{
	"icons/render.js": "7c2cd9e4f7dba7720f1356e3266c104b7d8a8df555d08c78d0c4ed8ab2e7872b",
	"mk/icons.mk":     "de61d27fcf7c5315c8618b270c546a50ebac3af72a58bdf03095db91d1deb81a",
}

// hasIcons reports whether this web app draws its icons from iconSource.
func hasIcons(fs afero.Fs, def Definition) (bool, error) {
	if !hasSmoke(def) {
		return false, nil
	}

	return afero.Exists(fs, iconSource)
}

// writeIcons writes the icon renderer where the app has a mark, and removes
// the hand copies it replaces. mk/icons.mk goes only once icons/render.js
// has, as the fragment's target is what runs a copy the app changed.
func writeIcons(fs afero.Fs, def Definition) error {
	ok, err := hasIcons(fs, def)
	if err != nil || !ok {
		return err
	}

	if err := afero.WriteFile(fs, path.Join(smokeDir, iconRenderer), iconRendererText, 0o644); err != nil {
		return err
	}

	for _, file := range []string{"icons/render.js", "mk/icons.mk"} {
		removed, err := removeIfUnchanged(fs, file, handIconCopies[file])
		if err != nil {
			return err
		}

		if !removed {
			if exists, err := afero.Exists(fs, file); err != nil || exists {
				return err
			}
		}
	}

	return nil
}

// removeIfUnchanged removes file where its SHA-256 is sum, and reports
// whether it did.
func removeIfUnchanged(fs afero.Fs, file, sum string) (bool, error) {
	b, err := afero.ReadFile(fs, file)

	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}

	if got := sha256.Sum256(b); hex.EncodeToString(got[:]) != sum {
		return false, nil
	}

	return true, fs.Remove(file)
}
