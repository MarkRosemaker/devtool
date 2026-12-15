package maintain

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"text/template"
	"unicode"
	"unicode/utf8"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v3"
)

const (
	commandsPath = "commands.yaml"
	commandsDir  = "internal/cmd"
	commandsGen  = commandsDir + "/cmds.gen.go"
)

var (
	//go:embed cmds.gen.go.tmpl
	commandsText string

	//go:embed run_cmd.go.tmpl
	runCmdText string

	commandsTmpl = template.Must(template.New(commandsGen).Parse(commandsText))
	runCmdTmpl   = template.Must(template.New("run_cmd.go").Parse(runCmdText))
)

// ErrCommands is a commands.yaml that cannot be turned into commands.
var ErrCommands = errors.New(commandsPath)

// CommandsTask writes internal/cmd/cmds.gen.go, the cobra commands commands.yaml describes, and a stub for each
// command's run function where the repository has none.
func CommandsTask(repo engine.Repo) engine.Task {
	return engine.Task{
		Name:  "commands",
		Short: "commands",
		Run: func(context.Context) error {
			return writeCommands(repo.Fs())
		},
	}
}

// command is a command commands.yaml describes, keyed by its use line.
type command struct {
	Aliases     []string            `yaml:"aliases"`
	Description string              `yaml:"description"`
	CustomShort string              `yaml:"short"`
	CustomLong  string              `yaml:"long"`
	Hidden      bool                `yaml:"hidden"`
	FlagSet     map[string]*cmdFlag `yaml:"flags"`
	Subcommands map[string]*command `yaml:"commands"`

	Use      string     `yaml:"-"`
	LongName string     `yaml:"-"`
	Parent   *command   `yaml:"-"`
	Flags    []*cmdFlag `yaml:"-"`
	Children []*command `yaml:"-"`
}

// cmdFlag is a persistent flag of a command, its type its default's.
type cmdFlag struct {
	Usage     string `yaml:"usage"`
	Shorthand string `yaml:"shorthand"`
	Default   any    `yaml:"default"`

	Name string `yaml:"-"`
	Func string `yaml:"-"`
}

func (c *command) Name() string    { return strings.Fields(c.Use)[0] }
func (c *command) Var() string     { return camel(c.LongName) + "Cmd" }
func (c *command) RunE() string    { return "run" + pascal(c.LongName) + "Cmd" }
func (c *command) Execute() string { return "Execute" + pascal(c.Name()) }

func (c *command) Short() string {
	if c.CustomShort != "" {
		return c.CustomShort
	}

	return c.Description
}

func (c *command) Long() string {
	switch {
	case c.CustomLong != "":
		return c.CustomLong
	case c.Description != "":
		return c.Description
	default:
		return c.CustomShort
	}
}

// DefaultLiteral is the flag's default as Go.
func (f *cmdFlag) DefaultLiteral() string {
	if _, ok := f.Default.([]any); ok {
		return "[]string{}"
	}

	return fmt.Sprintf("%#v", f.Default)
}

// readCommands reads commands.yaml into its apps, sorted, with every command's long name, parent and flags filled
// in; ok is false where there is none.
func readCommands(fsys afero.Fs) (apps []*command, ok bool, err error) {
	b, err := afero.ReadFile(fsys, commandsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}

	var byUse map[string]*command

	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)

	if err := dec.Decode(&byUse); err != nil && !errors.Is(err, io.EOF) {
		return nil, true, fmt.Errorf("%w: %w", ErrCommands, err)
	}

	if len(byUse) == 0 {
		return nil, true, fmt.Errorf("%w: no command", ErrCommands)
	}

	apps, err = settle(byUse, nil)

	return apps, true, err
}

// settle fills in the commands under parent, nil for the apps, sorted by use.
func settle(byUse map[string]*command, parent *command) ([]*command, error) {
	cmds := make([]*command, 0, len(byUse))

	for use, c := range byUse {
		if c == nil {
			c = &command{}
		}

		if len(strings.Fields(use)) == 0 {
			return nil, fmt.Errorf("%w: a command without a name", ErrCommands)
		}

		c.Use, c.Parent = use, parent

		// An app's own commands are named alone, as devtool-legacy named them, and deeper ones after their parent.
		switch {
		case parent == nil, parent.Parent == nil:
			c.LongName = c.Name()
		default:
			c.LongName = parent.LongName + "_" + c.Name()
		}

		for name, f := range c.FlagSet {
			if err := f.settle(name); err != nil {
				return nil, fmt.Errorf("%w: command %q: %w", ErrCommands, c.Name(), err)
			}

			c.Flags = append(c.Flags, f)
		}

		slices.SortFunc(c.Flags, func(a, b *cmdFlag) int { return strings.Compare(a.Name, b.Name) })

		children, err := settle(c.Subcommands, c)
		if err != nil {
			return nil, err
		}

		c.Children = children
		cmds = append(cmds, c)
	}

	slices.SortFunc(cmds, func(a, b *command) int { return strings.Compare(a.Use, b.Use) })

	return cmds, nil
}

func (f *cmdFlag) settle(name string) error {
	if f == nil {
		return fmt.Errorf("flag %q has no default to tell its type by", name)
	}

	f.Name = name

	switch f.Default.(type) {
	case string:
		f.Func = "String"
	case bool:
		f.Func = "Bool"
	case int:
		f.Func = "Int"
	case float64:
		f.Func = "Float64"
	case []any:
		f.Func = "StringArray"
	default:
		return fmt.Errorf("flag %q: a default of %#v tells no type: give a string, bool, number or list", name, f.Default)
	}

	if f.Shorthand != "" {
		if utf8.RuneCountInString(f.Shorthand) != 1 {
			return fmt.Errorf("flag %q: shorthand %q is not one character", name, f.Shorthand)
		}

		f.Func += "P"
	}

	return nil
}

// all lists cmds and every command under them, depth first.
func all(cmds []*command) []*command {
	var out []*command

	for _, c := range cmds {
		out = append(out, c)
		out = append(out, all(c.Children)...)
	}

	return out
}

func writeCommands(fsys afero.Fs) error {
	apps, ok, err := readCommands(fsys)
	if err != nil || !ok {
		return err
	}

	cmds := all(apps)

	declared, err := handDeclared(fsys)
	if err != nil {
		return err
	}

	for _, c := range cmds {
		names := []string{c.Var()}
		if c.Parent == nil {
			names = append(names, c.Execute())
		}

		for _, name := range names {
			if file, ok := declared[name]; ok {
				return fmt.Errorf("%w: %s declares %s, which devtool writes to %s from %s: delete it there",
					ErrCommands, file, name, commandsGen, commandsPath)
			}
		}
	}

	var buf bytes.Buffer
	if err := commandsTmpl.Execute(&buf, struct {
		Stamp string
		Apps  []*command
		All   []*command
	}{goGenerated, apps, cmds}); err != nil {
		return fmt.Errorf("rendering %s: %w", commandsGen, err)
	}

	src, err := format.Source(buf.Bytes())
	if err != nil {
		return fmt.Errorf("formatting %s: %w", commandsGen, err)
	}

	if err := fsys.MkdirAll(commandsDir, 0o755); err != nil {
		return err
	}

	if err := afero.WriteFile(fsys, commandsGen, src, 0o644); err != nil {
		return err
	}

	for _, c := range cmds {
		if _, ok := declared[c.RunE()]; ok {
			continue
		}

		if err := writeRunStub(fsys, c); err != nil {
			return err
		}
	}

	return nil
}

// writeRunStub starts the file a command's run function is written in, at internal/cmd/<long name>.go, with _cmd
// added where the name would make it a test file: a "test" under "hugo" would otherwise go to hugo_test.go, which
// only go test compiles.
func writeRunStub(fsys afero.Fs, c *command) error {
	name := c.LongName
	if strings.HasSuffix(name, "_test") {
		name += "_cmd"
	}

	file := path.Join(commandsDir, name+".go")
	if ok, err := afero.Exists(fsys, file); err != nil || ok {
		if ok {
			return fmt.Errorf("%w: %s has no %s for the command %q", ErrCommands, file, c.RunE(), c.Name())
		}

		return err
	}

	var buf bytes.Buffer
	if err := runCmdTmpl.Execute(&buf, c); err != nil {
		return fmt.Errorf("rendering %s: %w", file, err)
	}

	return afero.WriteFile(fsys, file, buf.Bytes(), 0o644)
}

// handDeclared maps each top-level name declared in internal/cmd's own Go files, generated and test files aside, to
// the file declaring it.
func handDeclared(fsys afero.Fs) (map[string]string, error) {
	entries, err := afero.ReadDir(fsys, commandsDir)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	} else if err != nil {
		return nil, err
	}

	declared := map[string]string{}
	fset := token.NewFileSet()

	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") ||
			strings.HasSuffix(name, ".gen.go") {
			continue
		}

		file := path.Join(commandsDir, name)

		src, err := afero.ReadFile(fsys, file)
		if err != nil {
			return nil, err
		}

		f, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}

		for _, d := range f.Decls {
			for _, n := range declNames(d) {
				declared[n] = file
			}
		}
	}

	return declared, nil
}

func declNames(d ast.Decl) []string {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil {
			return []string{d.Name.Name}
		}
	case *ast.GenDecl:
		var names []string

		for _, s := range d.Specs {
			switch s := s.(type) {
			case *ast.ValueSpec:
				for _, n := range s.Names {
					names = append(names, n.Name)
				}
			case *ast.TypeSpec:
				names = append(names, s.Name.Name)
			}
		}

		return names
	}

	return nil
}

// pascal joins the words of a name, split at dashes, underscores and spaces, each capitalised.
func pascal(s string) string {
	var b strings.Builder

	for w := range strings.FieldsFuncSeq(s, func(r rune) bool { return r == '-' || r == '_' || r == ' ' }) {
		r, n := utf8.DecodeRuneInString(w)
		b.WriteRune(unicode.ToUpper(r))
		b.WriteString(w[n:])
	}

	return b.String()
}

func camel(s string) string {
	p := pascal(s)
	r, n := utf8.DecodeRuneInString(p)

	return string(unicode.ToLower(r)) + p[n:]
}
