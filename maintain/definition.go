package maintain

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/afero"
	"golang.org/x/mod/semver"
)

// DefinitionPath is where a repository says what it is, in its own root.
//
// It is the repository's, not the portfolio's: a repository knows its own
// description, the topics it should carry and the coverage its tests last
// reported, and saying so there means the list of repositories to maintain can
// go back to being only a list.
const DefinitionPath = "devtool.json"

// Definition is what a repository says about itself.
//
// Facts, not presentation. What a README looks like — its tagline, its logo,
// the badges it adds of its own — is frontmatter in README/, where a person
// editing the page can see it. What the repository *is* belongs here, where
// something that never renders a page can read it.
type Definition struct {
	// Name is what the repository is called as a person reads it, such as a
	// web app's title, where the repository's own name is its address.
	Name string `json:"name,omitempty"`

	// Description and Topics are pushed to the repository's GitHub metadata.
	Description string   `json:"description,omitempty"`
	Topics      []string `json:"topics,omitempty"`

	// Coverage is what the tests last reported, as a percentage. Written by
	// "devtool test" and by a maintained run; read by whatever renders the
	// badge.
	Coverage float64 `json:"coverage,omitzero"`

	// DevtoolVersion is the build that last maintained this repository, so a
	// repository can say which generator produced what it holds.
	DevtoolVersion string `json:"devtoolVersion,omitempty"`

	// Kind is what sort of repository this is. Inferred once where the file
	// has none, and authoritative from then on: a wrong guess is fixed by
	// editing this line, not by rearranging directories.
	Kind Kind `json:"kind,omitempty"`

	// Reviewed is when an agent last went over the repository as devtool's
	// docs/review.md says: what "devtool reviews" orders by. It is written
	// below Kind, apart from what a run changes: next to DevtoolVersion, every
	// run on main made a review still open conflict.
	Reviewed time.Time `json:"reviewed,omitzero"`

	// Private is the repository's visibility, as GitHub last reported it to a
	// maintained run. A local run has no GitHub to ask, so it reads it here.
	Private bool `json:"private,omitzero"`

	// Tools pins the version of each tool the Makefile shells out to, by
	// name: see [pinTools] for how a pin moves.
	Tools map[string]string `json:"tools,omitempty"`

	// Resources are what the repository's code is built around, and
	// devtool generates the code that goes with them.
	Resources Resources `json:"resources,omitzero"`

	// Webapp is a web app's server, which [WebappTask] writes main.go for.
	Webapp *Webapp `json:"webapp,omitzero"`

	// Render and Neon are where a web app or a site runs, which a maintained
	// run finds once, with the keys to both, and the README links.
	Render *RenderService `json:"render,omitzero"`
	Neon   *NeonProject   `json:"neon,omitzero"`

	// Release is how "devtool release" builds and publishes the repository;
	// without it, the repository is not released.
	Release *Release `json:"release,omitzero"`

	// APILib is what an API library's generate.go is written from.
	APILib APILib `json:"apilib,omitzero"`

	// GoogleFont is the family on Google Fonts a Hugo font module serves,
	// named as Google names it, such as "PT Sans": its dependency update keeps
	// the module's font files and stylesheet at the family's latest.
	GoogleFont string `json:"googleFont,omitempty"`

	// untyped is set where the file had a database without its type, which
	// is then written down.
	untyped bool
}

// APILib is an API library's own say in its generate.go.
type APILib struct {
	// Debug generates the client in debug mode, which records the calls it
	// makes: a new library's, until it has proven itself and is stable.
	Debug bool `json:"debug,omitzero"`

	// Agent is the User-Agent the client sends, where the API wants one of
	// its own.
	Agent string `json:"agent,omitempty"`

	// Generate are commands run after the standard ones, such as a second
	// client for the API's WebSocket.
	Generate []string `json:"generate,omitempty"`

	// OwnGenerate says generate.go is the library's own, building its
	// specification otherwise, and devtool leaves it alone.
	OwnGenerate bool `json:"ownGenerate,omitzero"`
}

func (a APILib) equal(b APILib) bool {
	return a.Debug == b.Debug && a.Agent == b.Agent && slices.Equal(a.Generate, b.Generate) &&
		a.OwnGenerate == b.OwnGenerate
}

func (a APILib) isZero() bool { return a.equal(APILib{}) }

// Resources are a repository's declared resources.
type Resources struct {
	// Databases are laid out as [DatabasesTask] describes.
	Databases []Database `json:"databases,omitempty"`

	// Stores are laid out as [StoresTask] describes.
	Stores []Store `json:"stores,omitempty"`
}

// Store is one bucket of object storage that speaks S3, kept in by the
// package stores/<Name>. The bucket has the package's name.
type Store struct {
	Name string `json:"name"`
}

// Database is one database, which lives in databases/<Name>.
type Database struct {
	Name string `json:"name"`

	// Type is sqlite or postgres: a database on a server, reached at an
	// address given when it is opened. Loading gives a database without one
	// sqlite, and the next update writes it down.
	Type string `json:"type"`

	// Encrypted databases are opened with a key, which needs the ncruces
	// driver.
	Encrypted bool `json:"encrypted,omitzero"`

	// Per names what each copy of the database belongs to, where there
	// is one per something: one per world gives Path(world string).
	Per string `json:"per,omitempty"`
}

// RenderService is the service on Render built from the repository.
type RenderService struct {
	Service   string `json:"service"`
	Dashboard string `json:"dashboard"`
}

// NeonProject is the project on Neon holding the repository's databases.
type NeonProject struct {
	Project string `json:"project"`
}

// Console is the project's page in Neon's console.
func (p NeonProject) Console() string {
	return "https://console.neon.tech/app/projects/" + p.Project
}

// Release is how a repository is built and published as a GitHub release.
type Release struct {
	// Version is the release's version but its last number, such as "0.1".
	// The last number is how many commits the default branch holds, so it
	// only rises: release v0.1.123 is of the 123rd commit.
	Version string `json:"version"`

	// Make is the make target that builds what is released, given
	// VERSION_CODE, that last number, and VERSION_NAME, the whole version.
	// Either it or Android says how the release is built.
	Make string `json:"make,omitempty"`

	// Assets are the files the release carries, by the name each is
	// published under, from where the target writes it.
	Assets map[string]string `json:"assets,omitempty"`

	// Android has devtool build the release itself, as an Android app.
	Android *Android `json:"android,omitzero"`
}

// Android is an Ebiten game released as an Android app: the Go package bound
// into the app that android/ builds, published as <repository>.apk.
type Android struct {
	// Package is the Go package bound, such as "./mobile".
	Package string `json:"package"`

	// JavaPkg is the Java package the binding is generated under, which
	// android/ imports it from.
	JavaPkg string `json:"javapkg"`
}

// equal reports whether two releases say the same thing.
func (r *Release) equal(o *Release) bool {
	if r == nil || o == nil {
		return r == o
	}

	return r.Version == o.Version && r.Make == o.Make && maps.Equal(r.Assets, o.Assets) &&
		(r.Android == o.Android || r.Android != nil && o.Android != nil && *r.Android == *o.Android)
}

// Webapp is how a web app is served and installed.
type Webapp struct {
	// Port is where it listens locally. In the cloud, $PORT wins.
	Port int `json:"port"`

	// ThemeColor and BackgroundColor are how the installed app looks.
	ThemeColor      string `json:"themeColor,omitempty"`
	BackgroundColor string `json:"backgroundColor,omitempty"`

	// Auth lets only the one user in, in the cloud.
	Auth bool `json:"auth,omitzero"`

	// PWA says the app installs: a run sets it once it can, and refuses to
	// go on, naming what is missing, while it is set and cannot.
	PWA bool `json:"pwa,omitzero"`

	// Notifications has devtool keep the standard notification message in
	// api/asyncapi.json, and write pkg/ws/notification.go to send it with.
	Notifications bool `json:"notifications,omitzero"`
}

// equal reports whether two definitions say the same thing.
func (d Definition) equal(o Definition) bool {
	return d.Name == o.Name &&
		d.Description == o.Description &&
		slices.Equal(d.Topics, o.Topics) &&
		d.Coverage == o.Coverage &&
		d.DevtoolVersion == o.DevtoolVersion &&
		d.Reviewed.Equal(o.Reviewed) &&
		d.Kind == o.Kind &&
		d.Private == o.Private &&
		maps.Equal(d.Tools, o.Tools) &&
		slices.Equal(d.Resources.Databases, o.Resources.Databases) &&
		slices.Equal(d.Resources.Stores, o.Resources.Stores) &&
		(d.Webapp == o.Webapp || d.Webapp != nil && o.Webapp != nil && *d.Webapp == *o.Webapp) &&
		(d.Render == o.Render || d.Render != nil && o.Render != nil && *d.Render == *o.Render) &&
		(d.Neon == o.Neon || d.Neon != nil && o.Neon != nil && *d.Neon == *o.Neon) &&
		d.Release.equal(o.Release) &&
		d.APILib.equal(o.APILib) &&
		d.GoogleFont == o.GoogleFont
}

// LoadDefinition reads the repository's definition.
//
// A repository that has none is not an error: every repository predates this
// file, and one is written the first time something has a value to record.
func LoadDefinition(fs afero.Fs) (Definition, bool, error) {
	b, err := afero.ReadFile(fs, DefinitionPath)
	if errors.Is(err, os.ErrNotExist) {
		return Definition{}, false, nil
	} else if err != nil {
		return Definition{}, false, fmt.Errorf("reading %s: %w", DefinitionPath, err)
	}

	var def Definition
	if err := json.Unmarshal(b, &def); err != nil {
		return Definition{}, false, fmt.Errorf("%s: %w", DefinitionPath, err)
	}

	for i := range def.Resources.Databases {
		if def.Resources.Databases[i].Type == "" {
			def.Resources.Databases[i].Type = sqlite
			def.untyped = true
		}
	}

	if def.Kind != "" && !slices.Contains(kinds, def.Kind) {
		return Definition{}, false, fmt.Errorf("%s: unknown kind %q, want one of %s",
			DefinitionPath, def.Kind, kindList())
	}

	if def.GoogleFont != "" && def.Kind != KindHugo {
		return Definition{}, false, fmt.Errorf("%s: a googleFont on a %s, which is no Hugo module",
			DefinitionPath, cmp.Or(string(def.Kind), "repository of no kind yet"))
	}

	if !def.APILib.isZero() && def.Kind != KindAPILib {
		return Definition{}, false, fmt.Errorf("%s: an apilib section on a %s, which is no API library",
			DefinitionPath, cmp.Or(string(def.Kind), "repository of no kind yet"))
	}

	// Checked here, before anything is written, rather than where each is
	// used: a typo otherwise fails part-way through an update.
	for _, db := range def.Resources.Databases {
		if db.Type != sqlite && db.Type != postgres {
			return Definition{}, false, fmt.Errorf("%s: database %q has type %q, want %s or %s",
				DefinitionPath, db.Name, db.Type, sqlite, postgres)
		}
	}

	for tool, pin := range def.Tools {
		// Empty is not pinned yet; npm writes its versions without semver's leading "v".
		if pin != "" && !semver.IsValid(pin) && !semver.IsValid("v"+pin) {
			return Definition{}, false, fmt.Errorf("%s: tool %q is pinned to %q, which is no version",
				DefinitionPath, tool, pin)
		}
	}

	return def, true, nil
}

// SaveDefinition writes it back, formatted so a run's diff is one line per
// field that moved.
func SaveDefinition(fs afero.Fs, def Definition) error {
	b, err := json.Marshal(def, json.Deterministic(true),
		jsontext.Multiline(true), jsontext.WithIndent("\t"))
	if err != nil {
		return fmt.Errorf("%s: %w", DefinitionPath, err)
	}

	if !strings.HasSuffix(string(b), "\n") {
		b = append(b, '\n')
	}

	if err := afero.WriteFile(fs, DefinitionPath, b, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", DefinitionPath, err)
	}

	return nil
}
