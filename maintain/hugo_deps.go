package maintain

import (
	"context"

	"github.com/spf13/afero"
)

// hugoUpdater is what [UpdateHugoDependencies] updates, as hugorepo's
// repository does it.
type hugoUpdater interface {
	UpdateDependencies(ctx context.Context) error
	UpdateGoogleFont(ctx context.Context, family string) error
}

// UpdateHugoDependencies moves the modules of the Hugo repository in fs to
// their latest versions, then, where its definition names a Google font, the
// font module's files and stylesheet to that family's latest.
func UpdateHugoDependencies(ctx context.Context, fs afero.Fs, hugo hugoUpdater) error {
	if err := hugo.UpdateDependencies(ctx); err != nil {
		return err
	}

	def, _, err := LoadDefinition(fs)
	if err != nil || def.GoogleFont == "" {
		return err
	}

	return hugo.UpdateGoogleFont(ctx, def.GoogleFont)
}
