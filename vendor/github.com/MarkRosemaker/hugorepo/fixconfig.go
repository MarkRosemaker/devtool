package hugorepo

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/spf13/afero"
	"go.yaml.in/yaml/v3"
)

// A configFix is a setting Hugo has deprecated and where its value goes, as
// Hugo's own message names it.
type configFix struct {
	// key is the setting, its parts separated by dots, where * stands for any
	// one key, such as a language's.
	key string

	// to are the settings its value goes to, a * standing for the key the *
	// in key stood for. A setting already there keeps its value, as Hugo
	// prefers it. Empty where Hugo names none that takes the value as it is:
	// Fix then fails with advice, for a person to rewrite it.
	to     []string
	advice string

	// boolOnly limits the fix to a bool value, the only one Hugo deprecated.
	boolOnly bool

	// value turns the value into what the new setting takes, where it differs.
	value func(*yaml.Node) (*yaml.Node, bool)
}

// configFixes are what Fix rewrites in a configuration, from Hugo v0.173.
// Hugo falls back to imaging's quality for JPEG, WebP and AVIF, and to its
// compression and hint for WebP and AVIF, so each goes to all of those.
var configFixes = []configFix{
	{key: "languageCode", to: []string{"locale"}},
	{key: "languages.*.languageCode", to: []string{"languages.*.locale"}},
	{key: "languages.*.languageName", to: []string{"languages.*.label"}},
	{key: "languages.*.languageDirection", to: []string{"languages.*.direction"}},
	{key: "disableDefaultLanguageRedirect", to: []string{"disableDefaultSiteRedirect"}, boolOnly: true},
	{key: "minifyOutput", to: []string{"minify.minifyOutput"}, boolOnly: true},
	{key: "minify", to: []string{"minify.minifyOutput"}, boolOnly: true},
	{key: "cleanDestinationDir", to: []string{"build.cleanDestinationDir.enable"}, boolOnly: true},
	{
		key:   "markup.goldmark.renderHooks.image.enableDefault",
		to:    []string{"markup.goldmark.renderHooks.image.useEmbedded"},
		value: useEmbedded,
	},
	{
		key:   "markup.goldmark.renderHooks.link.enableDefault",
		to:    []string{"markup.goldmark.renderHooks.link.useEmbedded"},
		value: useEmbedded,
	},
	{key: "imaging.quality", to: []string{"imaging.jpeg.quality", "imaging.webp.quality", "imaging.avif.quality"}},
	{key: "imaging.compression", to: []string{"imaging.webp.compression", "imaging.avif.compression"}},
	{key: "imaging.hint", to: []string{"imaging.webp.hint", "imaging.avif.hint"}},
	{key: "imaging.exif", advice: "use imaging.meta, see https://gohugo.io/configuration/imaging/#meta"},
}

// useEmbedded is a render hook's useEmbedded for what its enableDefault was:
// fallback for true, never for false.
func useEmbedded(n *yaml.Node) (*yaml.Node, bool) {
	var on bool
	if n.Kind != yaml.ScalarNode || n.Decode(&on) != nil {
		return nil, false
	}

	v := "never"
	if on {
		v = "fallback"
	}

	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}, true
}

// fixConfigs rewrites the deprecated settings in the configuration of the
// repository and of each Hugo project in it, in every environment. It
// rewrites YAML through its node tree, which keeps the comments, and fails
// naming each deprecated setting it leaves: one in TOML or JSON, and one Hugo
// names no direct replacement for. A file with nothing to rewrite is left
// as it is.
func (r Repository) fixConfigs() error {
	mods, err := goMods(r)
	if err != nil {
		return err
	}

	var errs []error

	for _, mod := range mods {
		files, err := allConfigFiles(r, path.Dir(mod))
		if err != nil {
			return err
		}

		for _, f := range files {
			if err := r.fixConfig(f); err != nil {
				errs = append(errs, err)
			}
		}
	}

	return errors.Join(errs...)
}

// allConfigFiles returns the configuration files of the Hugo project in dir:
// hugo or config at its root, and the files of each environment in config.
func allConfigFiles(fsys afero.Fs, dir string) ([]configFile, error) {
	var files []configFile

	for _, base := range []string{"hugo", "config"} {
		for _, ext := range slices.Sorted(maps.Keys(decoders)) {
			name := path.Join(dir, base+ext)
			if ok, err := exists(fsys, name); err != nil {
				return nil, err
			} else if ok {
				files = append(files, configFile{name: name})
			}
		}
	}

	envs, err := afero.Glob(fsys, path.Join(dir, "config", "*"))
	if err != nil {
		return nil, err
	}

	for _, env := range envs {
		entries, err := afero.ReadDir(fsys, env)
		if err != nil {
			continue // a file named config/x, not an environment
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

			files = append(files, configFile{name: path.Join(env, e.Name()), key: key})
		}
	}

	return files, nil
}

// fixConfig rewrites the deprecated settings in one configuration file.
func (r Repository) fixConfig(f configFile) error {
	data, err := afero.ReadFile(r, f.name)
	if err != nil {
		return err
	}

	prefix := splitKey(f.key)

	if ext := path.Ext(f.name); ext != ".yaml" && ext != ".yml" {
		return leftInOtherFormat(f.name, prefix, data, decoders[ext])
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parsing %s: %w", f.name, err)
	}

	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}

	changed, left := fixMapping(doc.Content[0], prefix)

	var errs []error
	for _, l := range left {
		errs = append(errs, fmt.Errorf("%s: %s", f.name, l))
	}

	if changed {
		var b bytes.Buffer

		enc := yaml.NewEncoder(&b)
		enc.SetIndent(2)

		if err := enc.Encode(&doc); err != nil {
			return err
		}

		info, err := r.Stat(f.name)
		if err != nil {
			return err
		}

		if err := afero.WriteFile(r, f.name, b.Bytes(), info.Mode().Perm()); err != nil {
			return err
		}
	}

	return errors.Join(errs...)
}

// fixMapping rewrites the deprecated settings in the mapping a file holds,
// the setting named by prefix. It reports whether it changed anything, and
// what it left, a line each.
func fixMapping(root *yaml.Node, prefix []string) (changed bool, left []string) {
	for _, fix := range configFixes {
		inner, captured, ok := within(splitKey(fix.key), prefix)
		if !ok {
			continue
		}

		for _, m := range find(root, inner, captured) {
			value := m.parent.Content[m.index+1]
			if fix.boolOnly && (value.Kind != yaml.ScalarNode || value.Tag != "!!bool") {
				continue
			}

			key := strings.Join(fill(splitKey(fix.key), m.captured), ".")

			targets, use, ok := fix.targets(prefix, m.captured, value)
			if !ok {
				left = append(left, fmt.Sprintf("%s is deprecated: %s", key, use))
				continue
			}

			keyNode := m.parent.Content[m.index]
			m.parent.Content = slices.Delete(m.parent.Content, m.index, m.index+2)

			at := m.index
			for _, t := range targets {
				at = set(root, t, keyNode, m.parent, at)
			}

			changed = true
		}
	}

	return changed, left
}

// targets returns where a value of fix goes, within the file holding prefix,
// each already turned into what it takes; or, where it cannot go there,
// what to use instead.
func (fix configFix) targets(prefix, captured []string, value *yaml.Node) ([]target, string, bool) {
	if len(fix.to) == 0 {
		return nil, fix.advice, false
	}

	use := fix.use(captured)

	if fix.value != nil {
		v, ok := fix.value(value)
		if !ok {
			return nil, use, false
		}

		value = v
	}

	var targets []target

	for _, to := range fix.to {
		inner, _, ok := within(fill(splitKey(to), captured), prefix)
		if !ok || len(inner) == 0 {
			return nil, use, false
		}

		targets = append(targets, target{parts: inner, value: value})
	}

	return targets, "", true
}

// use says what to use in place of the setting, with the keys its *s stood
// for.
func (fix configFix) use(captured []string) string {
	if len(fix.to) == 0 {
		return fix.advice
	}

	to := make([]string, len(fix.to))
	for i, t := range fix.to {
		to[i] = strings.Join(fill(splitKey(t), captured), ".")
	}

	return "use " + strings.Join(to, " and ")
}

// A target is where a value goes: its parts within the file, and the value.
type target struct {
	parts []string
	value *yaml.Node
}

// set puts t's value at its key in root unless a value is there already,
// creating the mappings on the way. A key it creates in parent goes at at,
// where the deprecated one was, and carries old's comments; set returns
// where the next one goes.
func set(root *yaml.Node, t target, old, parent *yaml.Node, at int) int {
	m := root

	for i, part := range t.parts {
		j := keyIndex(m, part)
		if j >= 0 {
			if i == len(t.parts)-1 || m.Content[j+1].Kind != yaml.MappingNode {
				return at // set already, or not a mapping to go into
			}

			m = m.Content[j+1]

			continue
		}

		var v *yaml.Node
		if i == len(t.parts)-1 {
			v = t.value
		} else {
			v = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}

		k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: part}

		if m == parent {
			k.HeadComment, k.LineComment, k.FootComment = old.HeadComment, old.LineComment, old.FootComment
			m.Content = slices.Insert(m.Content, at, k, v)
			at += 2
		} else {
			m.Content = append(m.Content, k, v)
		}

		m = v
	}

	return at
}

// A match is a key find found: the mapping holding it, its index there, and
// the keys the *s stood for.
type match struct {
	parent   *yaml.Node
	index    int
	captured []string
}

// find returns the keys at parts in the mapping m, a * matching every key at
// its level, after the keys already captured.
func find(m *yaml.Node, parts, captured []string) []match {
	if m.Kind != yaml.MappingNode || len(parts) == 0 {
		return nil
	}

	var found []match

	for i := 0; i < len(m.Content); i += 2 {
		k := m.Content[i].Value
		if parts[0] != "*" && parts[0] != k {
			continue
		}

		c := captured
		if parts[0] == "*" {
			c = append(slices.Clone(captured), k)
		}

		if len(parts) == 1 {
			found = append(found, match{parent: m, index: i, captured: c})
		} else {
			found = append(found, find(m.Content[i+1], parts[1:], c)...)
		}
	}

	return found
}

// within returns the parts of key after prefix, the setting a file holds,
// with the keys of key's *s prefix stands for; ok is false where key is not
// in that setting.
func within(key, prefix []string) (inner, captured []string, ok bool) {
	if len(key) < len(prefix) {
		return nil, nil, false
	}

	for i, p := range prefix {
		switch key[i] {
		case "*":
			captured = append(captured, p)
		case p:
		default:
			return nil, nil, false
		}
	}

	return key[len(prefix):], captured, true
}

// fill replaces the *s of key with the keys captured, in order.
func fill(key, captured []string) []string {
	filled := slices.Clone(key)

	for i, p := range filled {
		if p == "*" && len(captured) > 0 {
			filled[i], captured = captured[0], captured[1:]
		}
	}

	return filled
}

// keyIndex returns where key is in the mapping m, or -1.
func keyIndex(m *yaml.Node, key string) int {
	for i := 0; i < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}

	return -1
}

// splitKey splits a setting into its parts; the whole configuration has none.
func splitKey(key string) []string {
	if key == "" {
		return nil
	}

	return strings.Split(key, ".")
}

// leftInOtherFormat reports each deprecated setting in a TOML or JSON file,
// which Fix does not rewrite, keeping their layout and comments being beyond
// a round trip through their decoders.
func leftInOtherFormat(name string, prefix []string, data []byte, decode func([]byte, any) error) error {
	var setting any
	if err := decode(data, &setting); err != nil {
		return fmt.Errorf("parsing %s: %w", name, err)
	}

	var errs []error

	for _, fix := range configFixes {
		inner, captured, ok := within(splitKey(fix.key), prefix)
		if !ok {
			continue
		}

		for _, keys := range lookup(setting, inner, captured) {
			key := strings.Join(fill(splitKey(fix.key), keys.captured), ".")
			if _, isBool := keys.value.(bool); fix.boolOnly && !isBool {
				continue
			}

			use := fix.use(keys.captured)

			errs = append(errs, fmt.Errorf("%s: %s is deprecated: %s; Fix rewrites only YAML", name, key, use))
		}
	}

	return errors.Join(errs...)
}

// A found value is one lookup found, and the keys the *s stood for.
type found struct {
	value    any
	captured []string
}

// lookup returns the values at parts in a decoded setting, a * matching every
// key at its level, in the order of their keys.
func lookup(setting any, parts, captured []string) []found {
	m, ok := setting.(map[string]any)
	if !ok || len(parts) == 0 {
		return nil
	}

	var all []found

	for _, k := range slices.Sorted(maps.Keys(m)) {
		if parts[0] != "*" && parts[0] != k {
			continue
		}

		c := captured
		if parts[0] == "*" {
			c = append(slices.Clone(captured), k)
		}

		if len(parts) == 1 {
			all = append(all, found{value: m[k], captured: c})
		} else {
			all = append(all, lookup(m[k], parts[1:], c)...)
		}
	}

	return all
}
