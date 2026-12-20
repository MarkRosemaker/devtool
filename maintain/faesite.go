package maintain

import (
	"errors"
	"fmt"
	"os"

	"github.com/MarkRosemaker/hugorepo"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v3"
)

// faesiteConfig is faesite's configuration, at a Fae Site's root.
const faesiteConfig = "config.yaml"

// faesiteTool keeps a Fae Site in step with its Notion workspace.
var faesiteTool = Tool{Name: "faesite", Package: "github.com/MarkRosemaker/faesite", Module: "github.com/MarkRosemaker/faesite"}

// isFaesite reports whether fsys holds a Fae Site: a Hugo repository whose
// root config.yaml names the Notion workspace it is written from.
func isFaesite(fsys afero.Fs) (bool, error) {
	if ok, err := hugorepo.IsHugo(fsys); err != nil || !ok {
		return false, err
	}

	b, err := afero.ReadFile(fsys, faesiteConfig)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("reading %s: %w", faesiteConfig, err)
	}

	var cfg struct {
		Notion map[string]any `yaml:"notion"`
	}
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return false, fmt.Errorf("reading %s: %w", faesiteConfig, err)
	}

	return len(cfg.Notion) > 0, nil
}
