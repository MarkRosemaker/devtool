package hugorepo

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/afero"
	"go.yaml.in/yaml/v3"
)

// configDir is the folder of a Hugo configuration split into files, the
// settings every environment shares.
const configDir = "config/_default"

// decoders are the formats Hugo reads a configuration in, by extension.
var decoders = map[string]func([]byte, any) error{
	".toml": toml.Unmarshal,
	".yaml": yaml.Unmarshal,
	".yml":  yaml.Unmarshal,
	".json": json.Unmarshal,
}

// configFile is a file of a Hugo configuration and the setting it holds: the
// whole configuration where key is empty, and the setting it is named after
// otherwise, as module.yaml in config/_default holds the module setting.
type configFile struct{ name, key string }

// configFiles returns the files of the repository's Hugo configuration: hugo
// or config at its root, and the files in config/_default.
func configFiles(fsys afero.Fs) ([]configFile, error) {
	var files []configFile

	for _, base := range []string{"hugo", "config"} {
		for _, ext := range slices.Sorted(maps.Keys(decoders)) {
			name := base + ext
			if ok, err := exists(fsys, name); err != nil {
				return nil, err
			} else if ok {
				files = append(files, configFile{name: name})
			}
		}
	}

	if ok, err := afero.DirExists(fsys, configDir); err != nil || !ok {
		return files, err
	}

	entries, err := afero.ReadDir(fsys, configDir)
	if err != nil {
		return nil, err
	}

	for _, e := range entries {
		ext := path.Ext(e.Name())
		if e.IsDir() || decoders[ext] == nil {
			continue
		}

		key := strings.TrimSuffix(e.Name(), ext)
		if key == "hugo" || key == "config" {
			key = ""
		}

		files = append(files, configFile{name: path.Join(configDir, e.Name()), key: key})
	}

	return files, nil
}

// Imports returns the modules the repository's Hugo configuration imports,
// each once, in the order the configuration lists them: its module.imports
// and its older theme setting, from every file of the configuration that
// holds them. Disabled imports are left out.
func (r Repository) Imports() ([]string, error) {
	files, err := configFiles(r)
	if err != nil {
		return nil, err
	}

	var imports []string

	for _, f := range files {
		data, err := afero.ReadFile(r, f.name)
		if err != nil {
			return nil, err
		}

		var setting any
		if err := decoders[path.Ext(f.name)](data, &setting); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", f.name, err)
		}

		switch f.key {
		case "":
			imports = append(imports, moduleImports(get(setting, "module"))...)
			imports = append(imports, themes(get(setting, "theme"))...)
		case "module":
			imports = append(imports, moduleImports(setting)...)
		case "theme":
			imports = append(imports, themes(setting)...)
		}
	}

	return unique(imports), nil
}

// moduleImports returns the paths a module setting imports, without the
// disabled ones.
func moduleImports(module any) []string {
	list, _ := get(module, "imports").([]any)

	var paths []string

	for _, imp := range list {
		if p, ok := imp.(string); ok {
			paths = append(paths, p)
			continue
		}

		if disabled, _ := get(imp, "disable").(bool); disabled {
			continue
		}

		if p, _ := get(imp, "path").(string); p != "" {
			paths = append(paths, p)
		}
	}

	return paths
}

// themes returns the paths a theme setting imports: one, a list, or a
// comma-separated list.
func themes(theme any) []string {
	var paths []string

	switch t := theme.(type) {
	case string:
		for p := range strings.SplitSeq(t, ",") {
			if p = strings.TrimSpace(p); p != "" {
				paths = append(paths, p)
			}
		}
	case []any:
		for _, p := range t {
			if p, ok := p.(string); ok && p != "" {
				paths = append(paths, p)
			}
		}
	}

	return paths
}

// get returns the value at key in a setting that is a map, ignoring case as
// Hugo does, and nil where there is none.
func get(setting any, key string) any {
	m, ok := setting.(map[string]any)
	if !ok {
		return nil
	}

	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}

	return nil
}

// unique returns list without repeats, in its order.
func unique(list []string) []string {
	seen := map[string]bool{}

	var out []string

	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}

	return out
}
