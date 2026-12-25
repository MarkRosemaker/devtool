// Command lintgen writes maintain/lint.yaml, the golangci-lint v2 config
// every repository in the portfolio is given, from the lintConfig value below
// — using MarkRosemaker/golangci-json, since golangci-lint's own config.Config has no
// supported way to marshal itself back out.
//
// Run via `go generate ./...` (see the directive in the repository's root
// main.go); never hand-edited.
package main

import (
	"encoding/json/jsontext"
	"log"
	"os"
	"slices"

	golangcijson "github.com/MarkRosemaker/golangci-json"
	"github.com/MarkRosemaker/json2yaml"
	"github.com/golangci/golangci-lint/v2/pkg/config"
	"gopkg.in/yaml.v3"
)

// lintConfig is which linters and formatters every repository in the
// portfolio is held to, and why. This is the one genuinely personal file in
// the lint pipeline — the choice of what to enable.
var lintConfig = config.Config{
	Version: "2",
	Linters: config.Linters{
		Default: config.GroupNone,
		Enable: []string{
			// steers tests towards the testing package's own helpers, which clean up after themselves,
			// and away from the os equivalents, which do not.
			"usetesting",
			// aligns struct tags and fixes their order.
			"tagalign",
			// enforces idiomatic testify usage.
			"testifylint",
			// checks for duplicate words in the source code.
			"dupword",
			// detects function and method with missing usage of context.Context
			"noctx",
			// adds/removes empty lines.
			"wsl_v5",
			// check exhaustiveness of enum switch statements
			"exhaustive",
			// checks for unchecked errors in Go code (could be critical bugs)
			"errcheck",
			// examines Go source code and reports suspicious constructs, roughly the same as 'go vet'
			"govet",
			// detects assignments to existing variables whose value is never read
			"ineffassign",
			// staticcheck's checks: bugs, simplifications, style, and quick fixes --fix applies
			"staticcheck",
			// reports constants, variables, functions, types and fields nothing uses
			"unused",

			// Bugs. Each finds little today; it is there for the code still to come.
			// a []any passed where ...any is meant, so the callee sees one argument
			"asasalint",
			// non-ASCII identifiers, which read alike and are not alike
			"asciicheck",
			// Unicode bidirectional controls, which make code read differently than it compiles
			"bidichk",
			// a //go: directive that the compiler ignores for a space or a typo
			"gocheckcompilerdirectives",
			// two durations multiplied, which squares the unit
			"durationcheck",
			// a json value the encoder cannot write, and an error checked that never occurs
			"errchkjson",
			// errors compared or switched on directly, which misses wrapped ones; %v where %w keeps the chain
			"errorlint",
			// a context made in a loop or closure from itself, so each round nests one deeper
			"fatcontext",
			// a func named like printf but not ending in f, which go vet's printf check then skips
			"goprintffuncname",
			// key-value pairs given to slog and its kind with a key missing its value
			"loggercheck",
			// append to a slice made with a non-zero length, which leaves zero values in front
			"makezero",
			// a struct (un)marshalled without tags, so its field names become the wire format
			"musttag",
			// an error logged or returned that a check just showed is nil
			"nilnesserr",
			// Sprintf("%s:%d") for a host and port, which breaks on IPv6
			"nosprintfhostport",
			// another package's variables assigned to, such as io.EOF
			"reassign",
			// rows.Err never checked after a sql.Rows loop
			"rowserrcheck",
			// a sql.Rows or sql.Stmt never closed
			"sqlclosecheck",
			// slog called with mixed key-value pairs and attributes
			"sloglint",
			// an OpenTelemetry span never ended
			"spancheck",
			// a type switch over a sum type that misses a member
			"gochecksumtype",
			// iota in a const block beside values that do not use it
			"iotamixing",
			// a replace directive to a local path, or a retract without a reason, left in go.mod
			"gomoddirectives",
			// diagnostics from go-critic's stable checks: bugs, performance and style.
			// ifElseChain is among them: an if-else chain of three or more reads better as a switch
			"gocritic",

			// Simpler code. These fix themselves under --fix.
			// copies of loop variables that Go 1.22 made unnecessary
			"copyloopvar",
			// golang.org/x/exp functions that the standard library now has
			"exptostd",
			// for i := 0; i < n; i++ where for i := range n says the same
			"intrange",
			// bytes and strings functions called through a conversion where the other package has one
			"mirror",
			// code that newer Go and its standard library can say more simply
			"modernize",
			// net/http header names not in canonical form
			"canonicalheader",
			// literals such as "GET" and 200 where net/http has a constant
			"usestdlibvars",
			// fmt.Sprintf where concatenation or strconv does the same faster
			"perfsprint",
			// conversions to the type a value already has
			"unconvert",
			// //nolint directives that suppress nothing, or are malformed
			"nolintlint",

			// Tests.
			// examples with no // Output:, which go test compiles but never checks
			"testableexamples",
			// test helpers that do not call t.Helper() first, so failures point into the helper
			"thelper",
			// a test that is parallel where its subtests are not, or the other way round
			"tparallel",
			// parameters that always receive the same value, and results that are always the same
			"unparam",

			// Documentation.
			// every exported identifier and every package has a doc comment; see revive's settings
			"revive",
			// comments end in a period
			"godot",

			// Considered and left out, on a survey of every repository in the portfolio:
			// - style rules at odds with idiomatic Go, or with the code here: varnamelen,
			//   noinlineerr, paralleltest, lll, goconst, wrapcheck, err113, mnd, gochecknoglobals,
			//   nonamedreturns, ireturn, testpackage, funcorder, embeddedstructfieldcheck, forbidigo
			// - nlreturn, which wsl_v5 covers
			// - wastedassign, which ineffassign covers but for a zero value always overwritten, and
			//   whose time grows with the square of a function's length: nearly a minute on a test
			//   that holds a slice of 200 KB as a literal. Excluding tests from it saves none of that
			// - complexity thresholds, which mostly hit table-driven tests: cyclop, gocognit,
			//   gocyclo, funlen, nestif, maintidx, dupl
			// - tagliatelle, which would fight the JSON names of the APIs the libraries wrap
			// - misspell, whose findings were all deliberate (test data, golangci-lint's own
			//   "importas" key) and whose --fix would have broken them
			// - gosec, contextcheck, bodyclose, nilerr, recvcheck, forcetypeassert, errname:
			//   mostly what the code does on purpose, such as reading the files a CLI is given
		},
		Settings: config.LintersSettings{
			Errcheck: config.ErrcheckSettings{
				ExcludeFunctions: []string{
					"(*os.File).Close",
					"(io.Closer).Close",
					"(io.ReadCloser).Close",
					"(github.com/spf13/afero.File).Close",
				},
			},
			Exhaustive: config.ExhaustiveSettings{
				Check: []string{"switch", "mapliteral"},
				// Presence of "default" case in switch statements satisfies exhaustiveness,
				// even if all enum members are not listed.
				DefaultSignifiesExhaustive: true,
			},
			Govet: config.GovetSettings{
				EnableAll: true,
				Disable: []string{
					// find structs that would use less memory if their fields were sorted
					// why not: messes up structs, removes comments
					"fieldalignment",
					// check for possible unintended shadowing of variables
					// why not: overeager, would force non-idiomatic code
					"shadow",
				},
			},
			Staticcheck: config.StaticCheckSettings{
				Checks: []string{
					// staticcheck's own default, and golangci-lint's: all but a few style checks
					"all", "-ST1000", "-ST1003", "-ST1016", "-ST1020", "-ST1021", "-ST1022",
					// could remove embedded field from selector
					// why not: the long form says which one is meant, as t.Integration.clone()
					// does beside t.Clone(); and --fix would rewrite it unasked
					"-QF1008",
				},
			},
			PerfSprint: config.PerfSprintSettings{
				// golangci-lint's defaults, but for concat-loop: --fix rewrites a string built in a
				// loop into a strings.Builder named like sSb450, and the strings here are short
				IntegerFormat: true,
				IntConversion: true,
				ErrorFormat:   true,
				ErrorF:        true,
				StringFormat:  true,
				SprintF1:      true,
				StrConcat:     true,
				BoolFormat:    true,
				HexFormat:     true,
			},
			Revive: config.ReviveSettings{
				// Only these two rules; naming and the rest stay with staticcheck.
				Rules: []config.ReviveRule{
					{
						Name: "exported",
						// A name that repeats its package, as settings.SettingsPath, is a matter for
						// whoever names it: renaming would break the importers of a library.
						Arguments: []any{"disableStutteringCheck"},
					},
					{Name: "package-comments"},
				},
			},
			TagAlign: config.TagAlignSettings{
				Align: true,
				Sort:  true,
				Order: []string{
					"json",
					"required",
					"description",
				},
				Strict: true,
			},
			Testifylint: config.TestifylintSettings{
				EnableAll: true,
				// Two checkers are off. require-error would rewrite assertions that are meant to
				// keep going after a failure into ones that stop the test. float-compare wants
				// every float comparison given a delta, which is wrong for the coverage figures
				// compared here as exact values.
				// TODO: consider removing one or both
				DisabledCheckers: []string{
					"require-error",
					"float-compare",
				},
			},
			UseTesting: config.UseTestingSettings{
				OSCreateTemp:      true,
				OSMkdirTemp:       true,
				OSSetenv:          true,
				OSTempDir:         true,
				OSChdir:           true,
				ContextBackground: true,
			},
			WSLv5: config.WSLv5Settings{
				// Allow cuddling a variable if it's used first in the immediate following block,
				// even if the statement with the block doesn't use the variable.
				AllowFirstInBlock: true,
				// Same as above,
				// but allows cuddling if the variable is used anywhere in the following (or nested) block.
				AllowWholeBlock: true,
				// If a block contains more than this number of lines,
				// the branch statement needs to be separated by whitespace.
				BranchMaxLines: 4,
				// Max number of cuddled statements allowed above block statements, go, defer and send.
				// Every cuddled statement must have at least one variable used in the block.
				// Respects allow-first-in-block and allow-whole-block.
				CuddleMaxStatements: 2,
			},
		},
		Exclusions: config.LinterExclusions{
			// TODO: possible values
			// 			    # Exclude generated files
			//     generated: strict
			//     # Log warnings for unused exclusion rules
			//     warn-unused: true
			//     # Predefined exclusion presets
			//     presets:
			//       - common-false-positives
			//     # Exclude specific paths from being reported (still analyzed)
			//     paths:
			//       - "vendor/.*"
			//     # Exclude specific rules for test files
			//     rules:
			//       - path: "_test\\.go$"
			//         linters:
			//           - errcheck
			//           - unused
			//           - gosec
			//           - forbidigo
			//       # CLI commands, runnable examples, and the example app profile legitimately print to stdout
			//       - path: "^cmd/"
			//         linters:
			//           - forbidigo
			//       - path: "^examples/"
			//         linters:
			//           - forbidigo
			//       - path: "^src/ray/app/example\\.go$"
			//         linters:
			//           - forbidigo
		},
	},
	Formatters: config.Formatters{
		Enable: []string{
			"gci",
			"gofumpt",
			"goimports",
			// TODO: Possible formatters:
			// "golines",
		},
		Settings: config.FormatterSettings{
			GoFumpt: config.GoFumptSettings{Extra: config.GoFumptExtra{
				// Groups function parameters with repeated types.
				GroupParams: true,
				// Clothes naked returns in functions with named results.
				ClotheReturns: true,
				// Multi-line function calls with the opening parenthesis at the end of a line should place the closing parenthesis at the start of a line.
				BalanceCalls: true,
			}},
		},
		Exclusions: config.FormatterExclusions{
			// Exclude generated files
			Generated: "strict",
		},
	},
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// run writes lintConfig to maintain/lint.yaml.
func run() error {
	// Sort enable/disable lists
	slices.Sort(lintConfig.Linters.Enable)
	slices.Sort(lintConfig.Linters.Disable)
	slices.Sort(lintConfig.Formatters.Enable)

	// golangci-json only marshals to JSON itself (see its README): converting to
	// YAML, the format golangci-lint actually reads, is this command's job.
	b, err := golangcijson.Marshal(lintConfig)
	if err != nil {
		return err
	}

	node, err := json2yaml.Convert(jsontext.Value(b))
	if err != nil {
		return err
	}

	f, err := os.Create("maintain/lint.yaml")
	if err != nil {
		return err
	}

	if err := yaml.NewEncoder(f).Encode(node); err != nil {
		f.Close()

		return err
	}

	return f.Close()
}
