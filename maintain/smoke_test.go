package maintain

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/afero"
)

func runSmoke(t *testing.T, repo *fakeRepo) {
	t.Helper()

	if err := SmokeTask(repo).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// A web app without a smoke test gets one: the harness, Playwright pinned, a
// smoke.js that opens the app, and the workflow that runs it.
func TestSmokeScaffolds(t *testing.T) {
	repo := webappRepo(t, gardenDefinition)
	runSmoke(t, repo)

	fs := repo.Fs()

	if got := readFile(t, fs, "smoke/harness.js"); got != string(smokeHarnessText) {
		t.Errorf("harness.js is not the harness:\n%s", got)
	}

	if got := readFile(t, fs, "smoke/smoke.js"); got != string(smokeStarterText) {
		t.Errorf("smoke.js is not the starter:\n%s", got)
	}

	pkg := readFile(t, fs, "smoke/package.json")
	for _, want := range []string{`"name": "gorepo-smoke"`, `"private": true`, `"playwright": "` + playwrightTool.Default + `"`} {
		if !strings.Contains(pkg, want) {
			t.Errorf("package.json lacks %s:\n%s", want, pkg)
		}
	}

	wf := readFile(t, fs, smokeWorkflow)
	for _, want := range []string{"# " + generatedBy, "pull_request:", "npx playwright install --with-deps chromium", "run: node smoke.js"} {
		if !strings.Contains(wf, want) {
			t.Errorf("the workflow lacks %q:\n%s", want, wf)
		}
	}
}

// The app's own smoke.js and dependencies stay; the harness and the pin are
// devtool's, and are put back.
func TestSmokeKeepsTheAppsOwn(t *testing.T) {
	repo := webappRepo(t, gardenDefinition)
	fs := repo.Fs()

	const own = "require('./harness').run(async (app) => { await app.open('/#/beds'); });\n"

	writeFile(t, fs, "smoke/smoke.js", own)
	writeFile(t, fs, "smoke/harness.js", "// edited\n")
	writeFile(t, fs, "smoke/package.json", `{"name": "garden-smoke", "dependencies": {"playwright": "1.0.0", "react": "18.3.1"}}`)

	runSmoke(t, repo)

	if got := readFile(t, fs, "smoke/smoke.js"); got != own {
		t.Errorf("smoke.js was replaced:\n%s", got)
	}

	if got := readFile(t, fs, "smoke/harness.js"); got != string(smokeHarnessText) {
		t.Errorf("an edited harness was left:\n%s", got)
	}

	pkg := readFile(t, fs, "smoke/package.json")
	for _, want := range []string{`"name": "garden-smoke"`, `"react": "18.3.1"`, `"playwright": "` + playwrightTool.Default + `"`} {
		if !strings.Contains(pkg, want) {
			t.Errorf("package.json lacks %s:\n%s", want, pkg)
		}
	}
}

// A smoke workflow somebody wrote is theirs; the generated one is rewritten.
func TestSmokeWorkflowOwnership(t *testing.T) {
	repo := webappRepo(t, gardenDefinition)
	fs := repo.Fs()

	const own = "name: Smoke\non: push\n"

	writeFile(t, fs, smokeWorkflow, own)
	runSmoke(t, repo)

	if got := readFile(t, fs, smokeWorkflow); got != own {
		t.Errorf("a workflow somebody wrote was replaced:\n%s", got)
	}

	writeFile(t, fs, smokeWorkflow, "# "+generatedBy+"\nname: Old\n")
	runSmoke(t, repo)

	if got := readFile(t, fs, smokeWorkflow); !strings.Contains(got, "name: Smoke") {
		t.Errorf("a generated workflow was not rewritten:\n%s", got)
	}
}

// A repository that is not a web app gets no smoke test.
func TestSmokeOnlyForWebapps(t *testing.T) {
	repo := &fakeRepo{}
	writeFile(t, repo.Fs(), DefinitionPath, `{"kind": "cli"}`)
	runSmoke(t, repo)

	if ok, err := afero.DirExists(repo.Fs(), "smoke"); err != nil || ok {
		t.Errorf("smoke/ written outside a web app (%v)", err)
	}
}

// fakePlaywright stands in for Playwright, recording what the harness asks of
// the page, so the harness runs without a browser.
const fakePlaywright = `const calls = [];
const page = {
  async exposeFunction() {},
  async addInitScript() {},
  on() {},
  async evaluate() { calls.push('evaluate'); },
  async waitForLoadState(state) { calls.push('waitForLoadState ' + state); },
  async waitForTimeout(ms) { calls.push('waitForTimeout ' + ms); },
};
process.on('exit', () => console.log(JSON.stringify(calls)));
module.exports = { chromium: { async launch() { return { async newPage() { return page; }, async close() {} }; } } };
`

// TestSayWaitsForThePageToRender: a socket message is given a moment to be
// rendered, not a wait for the network to go quiet, which answers at once on a
// page that has loaded, so a check right after say read the page as before.
func TestSayWaitsForThePageToRender(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("the harness runs in node, which is not installed:", err)
	}

	dir := t.TempDir()
	for name, content := range map[string]string{
		"smoke/harness.js":                       string(smokeHarnessText),
		"smoke/node_modules/playwright/index.js": fakePlaywright,
		"smoke/say.js":                           "require('./harness').run(async (app) => { await app.say('note', {}); });\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.CommandContext(t.Context(), node, "say.js")
	cmd.Dir = filepath.Join(dir, "smoke")

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}

	if want := `["evaluate","waitForTimeout 100"]`; !strings.Contains(string(out), want) {
		t.Errorf("say asked the page for something else than %s:\n%s", want, out)
	}
}

// fetchingPlaywright stands in for Playwright with a page that fetches what it
// goes to, so a test sees what the harness serves; it prints each body fetched.
const fetchingPlaywright = `const http = require('http');
const get = (url) => new Promise((done, fail) => http.get(url, (res) => {
  let body = '';
  res.on('data', (c) => { body += c; });
  res.on('end', () => done({ status: res.statusCode, body }));
}).on('error', fail));
const fetched = {};
const page = {
  async exposeFunction() {},
  async addInitScript() {},
  on() {},
  async goto(url) { if (url.startsWith('http')) fetched[new URL(url).pathname] = await get(url); this.base = new URL(url).origin; },
  async waitForLoadState() {},
  locator() { return { async innerText() { return 'a page'; } }; },
  async get(path) { fetched[path] = await get(this.base + path); },
};
process.on('exit', () => console.log(JSON.stringify(fetched)));
module.exports = { chromium: { async launch() { return { async newPage() { return page; }, async close() {} }; } } };
`

// TestThePageGetsTheSharedScripts: the page, frontend/'s or the app's own, gets
// the webapp library's scripts, from its vendored copy, as the library adds
// them, and /health answers, as server.js asks it.
func TestThePageGetsTheSharedScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("the harness runs in node, which is not installed:", err)
	}

	shell := "vendor/github.com/MarkRosemaker/webapp/shell/"

	for name, own := range map[string]string{
		"frontend's":    "",
		"the app's own": `, { serve: ({ path }) => path === '/' ? { type: 'text/html', body: '<html><head><title>own</title></head><body>own</body></html>' } : undefined }`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for path, content := range map[string]string{
				"smoke/harness.js":                       string(smokeHarnessText),
				"smoke/node_modules/playwright/index.js": fetchingPlaywright,
				"smoke/open.js": "require('./harness').run(async (app) => { await app.open('/'); " +
					"await app.page.get('/webapp/toasts.js'); await app.page.get('/health'); }" + own + ");\n",
				"frontend/index.html": "<html><head><title>garden</title></head><body>garden</body></html>",
				shell + "notify.js":   "// notify",
				shell + "server.js":   "// server",
				shell + "socket.js":   "// socket",
				shell + "toasts.js":   "// toasts",
				shell + "actions.js":  "// actions",
			} {
				path = filepath.Join(dir, path)
				if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
					t.Fatal(err)
				}

				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			cmd := exec.CommandContext(t.Context(), node, "open.js")
			cmd.Dir = filepath.Join(dir, "smoke")

			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}

			want := `<script src=\"/webapp/notify.js\"></script><script src=\"/webapp/server.js\"></script>` +
				`<script src=\"/webapp/socket.js\"></script><script src=\"/webapp/toasts.js\"></script>` +
				`<script src=\"/webapp/actions.js\"></script></head>`
			if !strings.Contains(string(out), want) {
				t.Errorf("the page has not the shared scripts before </head>:\n%s", out)
			}

			if !strings.Contains(string(out), `"/webapp/toasts.js":{"status":200,"body":"// toasts"}`) {
				t.Errorf("the shared script is not served from the vendored library:\n%s", out)
			}

			if !strings.Contains(string(out), `"/health":{"status":200`) {
				t.Errorf("/health does not answer, which server.js waits on:\n%s", out)
			}
		})
	}
}

// requestingPlaywright stands in for Playwright with a page whose requests a
// test starts and ends itself, through page.begin and page.end.
const requestingPlaywright = `const listeners = {};
const page = {
  async exposeFunction() {},
  async addInitScript() {},
  on(event, fn) { (listeners[event] = listeners[event] || []).push(fn); },
  begin(r) { (listeners.request || []).forEach((fn) => fn(r)); },
  end(r) { (listeners.requestfinished || []).forEach((fn) => fn(r)); },
};
module.exports = { chromium: { async launch() { return { async newPage() { return page; }, async close() {} }; } } };
`

// TestSettleWaitsForTheRequests: settle waits for a request a click starts to
// end and half a second after, rather than answering at once as Playwright's
// networkidle does on a page that has loaded, and lets go of one the page
// keeps open, such as a video's, after two seconds.
func TestSettleWaitsForTheRequests(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("the harness runs in node, which is not installed:", err)
	}

	dir := t.TempDir()
	for name, content := range map[string]string{
		"smoke/harness.js":                       string(smokeHarnessText),
		"smoke/node_modules/playwright/index.js": requestingPlaywright,
		"smoke/settle.js": `require('./harness').run(async (app) => {
  const took = async () => { const t = Date.now(); await app.settle(); return Date.now() - t; };
  // a page quiet a while since it loaded, as a click finds it
  await new Promise((done) => setTimeout(done, 700));
  setTimeout(() => app.page.begin('click'), 200);
  setTimeout(() => app.page.end('click'), 600);
  const click = await took();
  app.page.begin('video');
  const video = await took();
  console.log(JSON.stringify({ click, video }));
});
`,
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.CommandContext(t.Context(), node, "settle.js")
	cmd.Dir = filepath.Join(dir, "smoke")

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}

	var took struct {
		Click int `json:"click"`
		Video int `json:"video"`
	}

	line := out[:bytes.IndexByte(out, '\n')+1]
	if err := json.Unmarshal(line, &took); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}

	// The click's request ends at 600ms, and half a second of quiet follows.
	if took.Click < 1100 || took.Click > 2500 {
		t.Errorf("settle took %dms after a click whose request ends at 600ms, want 1100 to 2500", took.Click)
	}

	if took.Video < 2000 || took.Video > 4000 {
		t.Errorf("settle took %dms beside a request kept open, want 2000 to 4000", took.Video)
	}
}

// TestScriptClashes: two of the page's classic scripts declaring the same name
// at their top level fail the test, saying where; a module, a script from
// elsewhere and what a script keeps inside a function of its own do not.
func TestScriptClashes(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("the harness runs in node, which is not installed:", err)
	}

	for name, tc := range map[string]struct {
		editor string
		want   []string
	}{
		"a clash": {
			editor: "// the editor\nfunction Field() {}\n",
			want:   []string{"frontend/editor.jsx:2 declares Field, as frontend/rituals.jsx:3 does", "Rename one."},
		},
		"none": {editor: "function EditorField() {}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for path, content := range map[string]string{
				"smoke/harness.js":                       string(smokeHarnessText),
				"smoke/node_modules/playwright/index.js": fakePlaywright,
				"smoke/run.js":                           "require('./harness').run(async () => {});\n",
				"frontend/index.html": `<html><head><script src="https://cdn.example/react.js"></script>` +
					`<script src="src/api.js"></script><script type="text/babel" src="rituals.jsx"></script>` +
					`<script type="text/babel" src="editor.jsx"></script><script type="module" src="mod.js"></script></head></html>`,
				"frontend/src/api.js":  "(function () {\n  function Field() {}\n  const api = {};\n})();\n",
				"frontend/rituals.jsx": "const MOODS = [];\n\nfunction Field() {}\n",
				"frontend/editor.jsx":  tc.editor,
				"frontend/mod.js":      "function Field() {}\nconst MOODS = 1;\n",
			} {
				path = filepath.Join(dir, path)
				if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
					t.Fatal(err)
				}

				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			cmd := exec.CommandContext(t.Context(), node, "run.js")
			cmd.Dir = filepath.Join(dir, "smoke")

			out, err := cmd.CombinedOutput()
			if tc.want == nil {
				if err != nil {
					t.Fatalf("no two scripts declare the same, and the test failed: %v:\n%s", err, out)
				}

				return
			}

			if err == nil {
				t.Fatalf("two scripts declare Field, and the test passed:\n%s", out)
			}

			for _, want := range tc.want {
				if !strings.Contains(string(out), want) {
					t.Errorf("the failure does not say %q:\n%s", want, out)
				}
			}

			if n := strings.Count(string(out), " declares "); n != 1 {
				t.Errorf("want the one clash, got %d:\n%s", n, out)
			}
		})
	}
}

// TestDisabledButtonsSayWhy: a disabled button with no title near it fails the
// test, one disabled after the page loaded too, where its own title, or its
// label's, says on hover why it is disabled. It runs in a real Chromium, where
// one is installed.
func TestDisabledButtonsSayWhy(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("the harness runs in node, which is not installed:", err)
	}

	dir := t.TempDir()

	resolve := exec.CommandContext(t.Context(), node, "-e", "process.stdout.write(require.resolve('playwright'))")
	resolve.Dir = dir

	playwright, err := resolve.Output()
	if err != nil {
		t.Skip("a real browser is needed, and Playwright is not installed:", err)
	}

	for name, content := range map[string]string{
		"smoke/harness.js":                       string(smokeHarnessText),
		"smoke/node_modules/playwright/index.js": "module.exports = require(" + strconv.Quote(string(playwright)) + ");\n",
		"smoke/open.js":                          "require('./harness').run(async (app) => { await app.open('/'); });\n",
		"frontend/index.html": `<html><head><title>garden</title></head><body>
<button disabled title="Nothing to water yet">Water</button>
<label title="Pick a bed first"><input type="checkbox" disabled> Mulch</label>
<button id="later">Weed</button>
<script>setTimeout(() => { document.getElementById('later').disabled = true; }, 50);</script>
</body></html>`,
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.CommandContext(t.Context(), node, "open.js")
	cmd.Dir = filepath.Join(dir, "smoke")

	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("the test passed with a disabled button saying nothing on hover:\n%s", out)
	}

	if !strings.Contains(string(out), "a disabled button says nothing on hover of why it is disabled: Weed") {
		t.Errorf("the failure does not name the button disabled after the page loaded:\n%s", out)
	}

	for _, explained := range []string{"Water", "Mulch"} {
		if strings.Contains(string(out), "disabled: "+explained) {
			t.Errorf("%s says on hover why it is disabled, yet failed the test:\n%s", explained, out)
		}
	}
}
