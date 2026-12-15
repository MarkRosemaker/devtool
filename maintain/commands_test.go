package maintain

import (
	"errors"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/spf13/afero"
)

// snapchatCommands is snapchat-dl's commands.yaml, cut short.
const snapchatCommands = `snapchat-dl:
  short: Download user stories from Snapchat.
  flags:
    batch-file:
      usage: Read usernames from batch file (one username per line).
      shorthand: i
      default: ''
    limit-story:
      usage: Set maximum number of stories to download.
      shorthand: l
      default: -1
    dump-json:
      usage: Save metadata to a JSON file next to downloaded videos/pictures.
      default: false
`

// nestedCommands has subcommands two levels deep, and a flag of each kind.
const nestedCommands = `tool:
  description: Does things.
  commands:
    format <path>:
      aliases: [fmt, f]
      short: Format files
      long: Formats every file given.
      flags:
        types:
          usage: the types to format
          shorthand: t
          default: []
        ratio:
          usage: how much
          default: 0.5
      commands:
        gofiles:
          short: Format Go files
          hidden: true
        test:
          short: Check the formatting
`

func commandsFs(t *testing.T, yaml string, files map[string]string) afero.Fs {
	t.Helper()

	fsys := afero.NewMemMapFs()
	write(t, fsys, commandsPath, yaml)

	for p, s := range files {
		write(t, fsys, p, s)
	}

	return fsys
}

func generated(t *testing.T, fsys afero.Fs) string {
	t.Helper()

	b, err := afero.ReadFile(fsys, commandsGen)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := parser.ParseFile(token.NewFileSet(), commandsGen, b, 0); err != nil {
		t.Fatalf("not Go: %v\n%s", err, b)
	}

	return string(b)
}

func wantLines(t *testing.T, got string, want ...string) {
	t.Helper()

	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("lacks %q:\n%s", w, got)
		}
	}
}

func TestCommandsTask(t *testing.T) {
	repo := &fakeRepo{}
	write(t, repo.Fs(), commandsPath, snapchatCommands)
	write(t, repo.Fs(), "internal/cmd/snapchat-dl.go", "package cmd\n\nfunc runSnapchatDlCmd() {}\n")

	if err := CommandsTask(repo).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	got := generated(t, repo.Fs())

	if !strings.HasPrefix(got, goGenerated+"\n") {
		t.Errorf("not stamped:\n%s", got)
	}

	wantLines(t, got,
		"func ExecuteSnapchatDl() {",
		"if err := snapchatDlCmd.Execute(); err != nil {",
		`Use:           "snapchat-dl",`,
		`Short:         "Download user stories from Snapchat.",`,
		`Long:          "Download user stories from Snapchat.",`,
		"RunE:          runSnapchatDlCmd,",
		"SilenceUsage:  true,",
		`snapchatDlCmd.PersistentFlags().StringP("batch-file", "i", "", "Read usernames from batch file (one username per line).")`,
		`snapchatDlCmd.PersistentFlags().Bool("dump-json", false, "Save metadata to a JSON file next to downloaded videos/pictures.")`,
		`snapchatDlCmd.PersistentFlags().IntP("limit-story", "l", -1, "Set maximum number of stories to download.")`,
		"viper.BindPFlags(snapchatDlCmd.PersistentFlags())",
	)

	if strings.Index(got, `"batch-file"`) > strings.Index(got, `"dump-json"`) {
		t.Error("flags are not in order")
	}

	if ok, _ := afero.Exists(repo.Fs(), "internal/cmd/snapchat-dl.go.stub"); ok {
		t.Error("wrote a stub")
	}
}

func TestCommandsNested(t *testing.T) {
	fsys := commandsFs(t, nestedCommands, nil)

	if err := writeCommands(fsys); err != nil {
		t.Fatal(err)
	}

	got := generated(t, fsys)

	wantLines(t, got,
		"func ExecuteTool() {",
		`Use:           "format <path>",`,
		`Aliases:       []string{"fmt", "f"},`,
		`Short:         "Format files",`,
		`Long:          "Formats every file given.",`,
		`Short:         "Does things.",`,
		"RunE:          runFormatCmd,",
		"RunE:          runFormatGofilesCmd,",
		"Hidden:        true,",
		"toolCmd.AddCommand(formatCmd)",
		"formatCmd.AddCommand(formatGofilesCmd)",
		`formatCmd.PersistentFlags().Float64("ratio", 0.5, "how much")`,
		`formatCmd.PersistentFlags().StringArrayP("types", "t", []string{}, "the types to format")`,
	)

	if strings.Contains(got, "func ExecuteFormat") {
		t.Error("a subcommand got an Execute of its own")
	}

	for file, run := range map[string]string{
		"internal/cmd/tool.go":           "func runToolCmd(",
		"internal/cmd/format.go":         "func runFormatCmd(",
		"internal/cmd/format_gofiles.go": "func runFormatGofilesCmd(",
		// Not format_test.go, which only go test would compile.
		"internal/cmd/format_test_cmd.go": "func runFormatTestCmd(",
	} {
		b, err := afero.ReadFile(fsys, file)
		if err != nil || !strings.Contains(string(b), run) {
			t.Errorf("%s: %s, %v", file, b, err)
		}
	}
}

func TestCommandsWithoutFile(t *testing.T) {
	fsys := afero.NewMemMapFs()

	if err := CommandsTask(&fakeRepo{fs: fsys}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if ok, _ := afero.Exists(fsys, commandsGen); ok {
		t.Fatal("wrote commands without a commands.yaml")
	}
}

func TestCommandsRefuse(t *testing.T) {
	for name, tc := range map[string]struct {
		yaml  string
		files map[string]string
		want  string
	}{
		"hand-written command": {snapchatCommands, map[string]string{
			"internal/cmd/cmds.go": "package cmd\n\nvar snapchatDlCmd = 1\n\nfunc runSnapchatDlCmd() {}\n",
		}, "internal/cmd/cmds.go declares snapchatDlCmd"},
		"hand-written execute": {snapchatCommands, map[string]string{
			"internal/cmd/x.go": "package cmd\n\nfunc ExecuteSnapchatDl() {}\n\nfunc runSnapchatDlCmd() {}\n",
		}, "declares ExecuteSnapchatDl"},
		"run file without the function": {snapchatCommands, map[string]string{
			"internal/cmd/snapchat-dl.go": "package cmd\n",
		}, "has no runSnapchatDlCmd"},
		"not Go":              {snapchatCommands, map[string]string{"internal/cmd/x.go": "package"}, "expected"},
		"unknown key":         {"app:\n  required: always\n", nil, "field required not found"},
		"two-letter short":    {"app:\n  flags:\n    f:\n      shorthand: ab\n      default: ''\n", nil, "not one character"},
		"no default":          {"app:\n  flags:\n    f:\n      usage: x\n", nil, "tells no type"},
		"map default":         {"app:\n  flags:\n    f:\n      default: {a: 1}\n", nil, "tells no type"},
		"empty flag":          {"app:\n  flags:\n    f:\n", nil, "no default"},
		"no commands":         {"", nil, "no command"},
		"not YAML":            {"app: [\n", nil, "commands.yaml"},
		"nameless":            {"' ': {}\n", nil, "without a name"},
		"nameless subcommand": {"app:\n  commands:\n    ' ': {}\n", nil, "without a name"},
		"bad subcommand flag": {"app:\n  commands:\n    sub:\n      flags:\n        f:\n", nil, `command "sub"`},
	} {
		t.Run(name, func(t *testing.T) {
			fsys := commandsFs(t, tc.yaml, tc.files)

			err := writeCommands(fsys)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}

			if tc.files == nil && !errors.Is(err, ErrCommands) {
				t.Errorf("%v is not %v", err, ErrCommands)
			}
		})
	}
}

func TestCommandsSkipsGeneratedAndTests(t *testing.T) {
	fsys := commandsFs(t, "app: {}\n", map[string]string{
		commandsGen:                 "package cmd\n\nvar appCmd = 1\n",
		"internal/cmd/app_test.go":  "package cmd\n\nvar appCmd = 2\n",
		"internal/cmd/app.go":       "package cmd\n\ntype runner struct{}\n\nfunc (runner) x() {}\n\nfunc runAppCmd() {}\n",
		"internal/cmd/sub/notes.go": "not go",
	})

	if err := writeCommands(fsys); err != nil {
		t.Fatal(err)
	}

	wantLines(t, generated(t, fsys), "appCmd = &cobra.Command{")
}

func TestPascal(t *testing.T) {
	for in, want := range map[string]string{
		"snapchat-dl": "SnapchatDl", "format_gofiles": "FormatGofiles", "a b": "AB", "x": "X", "": "",
	} {
		if got := pascal(in); got != want {
			t.Errorf("pascal(%q) = %q, want %q", in, got, want)
		}
	}

	if got := camel("snapchat-dl"); got != "snapchatDl" {
		t.Errorf("camel = %q", got)
	}
}
