package maintain

import (
	"bytes"
	"encoding/json/v2"
	"go/format"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/MarkRosemaker/asyncapi"
	"github.com/spf13/afero"
)

const notifyingDefinition = `{
	"name": "Pocket Garden",
	"description": "What to water when",
	"kind": "webapp",
	"webapp": {"port": 8090, "notifications": true}
}
`

// socketSpec is a web app's socket with a message of its own, and no notification.
const socketSpec = `{
  "asyncapi": "3.0.0",
  "info": {"title": "Pocket Garden", "version": "1.0.0"},
  "channels": {
    "updates": {
      "address": "/api/ws",
      "messages": {"watered": {"$ref": "#/components/messages/watered"}}
    }
  },
  "operations": {
    "sendUpdates": {
      "action": "send",
      "channel": {"$ref": "#/channels/updates"},
      "messages": [{"$ref": "#/channels/updates/messages/watered"}]
    }
  },
  "components": {
    "messages": {"watered": {"payload": {"$ref": "#/components/schemas/Watered"}}},
    "schemas": {"Watered": {"type": "object", "properties": {"plant": {"type": "string"}}}}
  }
}
`

// spec is the spec as it is now, read as plain JSON.
func spec(t *testing.T, fs afero.Fs) map[string]any {
	t.Helper()

	var doc map[string]any
	if err := json.Unmarshal([]byte(readFile(t, fs, asyncapiPath)), &doc); err != nil {
		t.Fatal(err)
	}

	return doc
}

// at is the value at the path of keys in doc, nil where there is none.
func at(doc any, keys ...string) any {
	for _, k := range keys {
		m, ok := doc.(map[string]any)
		if !ok {
			return nil
		}

		doc = m[k]
	}

	return doc
}

// With "notifications" set, the spec gets the standard notification: its
// schemas and message, the message on the channel and an operation sending
// it. What else the spec says stays as it was, in its order, and the code
// sending it is written beside the socket's. A second run changes nothing.
func TestNotificationsKept(t *testing.T) {
	repo := webappRepo(t, notifyingDefinition)
	fs := repo.Fs()
	writeFile(t, fs, asyncapiPath, socketSpec)

	if err := runWebapp(t, repo); err != nil {
		t.Fatal(err)
	}

	doc := spec(t, fs)

	for _, want := range [][]string{
		{"components", "schemas", "Notification", "properties", "pushed"},
		{"components", "schemas", "NotificationLevel"},
		{"components", "schemas", "NotificationType"},
		{"components", "messages", "notification", "payload"},
		{"channels", "updates", "messages", "notification"},
		{"operations", "sendNotification", "channel"},
	} {
		if at(doc, want...) == nil {
			t.Errorf("the spec has no %s", strings.Join(want, "."))
		}
	}

	if got := at(doc, "operations", "sendNotification", "messages"); got == nil ||
		at(got.([]any)[0], "$ref") != "#/channels/updates/messages/notification" {
		t.Errorf("sendNotification sends %v; want the channel's notification", got)
	}

	if at(doc, "components", "schemas", "Watered") == nil || at(doc, "operations", "sendUpdates") == nil {
		t.Error("the app's own message went")
	}

	written := readFile(t, fs, asyncapiPath)
	if _, schemas, _ := strings.Cut(written, `"schemas"`); strings.Index(schemas, `"Notification"`) < strings.Index(schemas, `"Watered"`) {
		t.Error("the app's own schema no longer comes first")
	}

	src := readFile(t, fs, notificationGo)
	if !strings.HasPrefix(src, goGenerated) || !strings.Contains(src, "func (h *Hub) Notify(") {
		t.Errorf("%s is not devtool's:\n%s", notificationGo, src)
	}

	if err := runWebapp(t, repo); err != nil {
		t.Fatal(err)
	}

	if again := readFile(t, fs, asyncapiPath); again != written {
		t.Errorf("a second run changed the spec:\n%s", again)
	}
}

// The spec is written as the asyncapi library writes it, as asyncapi-flatten
// does after it in go generate: loading what devtool wrote and writing it
// again changes nothing, so neither rewrites the other's.
func TestNotificationsWrittenAsTheLibraryWrites(t *testing.T) {
	repo := webappRepo(t, notifyingDefinition)
	fs := repo.Fs()
	writeFile(t, fs, asyncapiPath, socketSpec)

	if err := runWebapp(t, repo); err != nil {
		t.Fatal(err)
	}

	written := readFile(t, fs, asyncapiPath)

	doc, err := asyncapi.LoadFromDataJSON([]byte(written))
	if err != nil {
		t.Fatal(err)
	}

	var again bytes.Buffer
	if err := doc.WriteJSON(&again); err != nil {
		t.Fatal(err)
	}

	if again.String() != written {
		t.Errorf("the library writes the spec otherwise:\n%s", again.String())
	}
}

// A spec with a notification of the app's own has it replaced, in its place,
// and an operation already sending it is the one that does.
func TestNotificationsReplaced(t *testing.T) {
	repo := webappRepo(t, notifyingDefinition)
	fs := repo.Fs()
	writeFile(t, fs, asyncapiPath, `{
  "channels": {"toasts": {"messages": {"notification": {"$ref": "#/components/messages/notification"}}}},
  "operations": {
    "publishNotification": {
      "action": "send",
      "channel": {"$ref": "#/channels/toasts"},
      "messages": [{"$ref": "#/channels/toasts/messages/notification"}]
    }
  },
  "components": {
    "messages": {
      "notification": {"payload": {"$ref": "#/components/schemas/Notification"}},
      "later": {"payload": {"$ref": "#/components/schemas/Later"}}
    },
    "schemas": {
      "Notification": {"type": "object", "properties": {"title": {"type": "string"}, "silent": {"type": "boolean"}}},
      "Later": {"type": "string"}
    }
  }
}
`)

	if err := runWebapp(t, repo); err != nil {
		t.Fatal(err)
	}

	doc := spec(t, fs)

	if at(doc, "components", "schemas", "Notification", "properties", "silent") != nil {
		t.Error("the app's own field of the notification stayed")
	}

	if at(doc, "components", "schemas", "Notification", "properties", "url") == nil {
		t.Error("the notification is not the standard one")
	}

	if at(doc, "operations", "sendNotification") != nil {
		t.Error("a second operation sends the notification")
	}

	written := readFile(t, fs, asyncapiPath)
	if i, j := strings.Index(written, `"Notification"`), strings.Index(written, `"Later"`); j < i {
		t.Error("the notification moved from its place")
	}

	if _, messages, _ := strings.Cut(written, `"messages": {
      "notification"`); !strings.Contains(messages, `"later"`) {
		t.Error("the notification message moved from its place")
	}
}

// devtool refuses what it cannot keep the notification in: no spec, a spec
// with more than one channel, and a notification.gen.go of the app's own.
func TestNotificationsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"no spec": {nil, `"notifications" is set, but there is no api/asyncapi.json`},
		"two channels": {
			map[string]string{asyncapiPath: `{"channels": {"a": {}, "b": {}}}`},
			"the socket's one channel, and there are 2",
		},
		"the app's own code": {
			map[string]string{asyncapiPath: socketSpec, notificationGo: "package ws\n"},
			"pkg/ws/notification.gen.go is the app's own",
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := webappRepo(t, notifyingDefinition)
			for path, content := range c.files {
				writeFile(t, repo.Fs(), path, content)
			}

			if err := runWebapp(t, repo); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v; want it refused, saying %q", err, c.want)
			}
		})
	}
}

// Unset, the spec is left alone, and the code devtool wrote goes; a file of
// the app's own at its path stays.
func TestNotificationsUnset(t *testing.T) {
	repo := webappRepo(t, gardenDefinition)
	fs := repo.Fs()
	writeFile(t, fs, asyncapiPath, socketSpec)
	writeFile(t, fs, notificationGo, goGenerated+"\n\npackage ws\n")

	if err := runWebapp(t, repo); err != nil {
		t.Fatal(err)
	}

	if readFile(t, fs, asyncapiPath) != socketSpec {
		t.Error("the spec changed")
	}

	if ok, _ := afero.Exists(fs, notificationGo); ok {
		t.Errorf("%s stayed once notifications were unset", notificationGo)
	}

	writeFile(t, fs, notificationGo, "package ws\n")

	if err := runWebapp(t, repo); err != nil {
		t.Fatal(err)
	}

	if ok, _ := afero.Exists(fs, notificationGo); !ok {
		t.Error("the app's own file went")
	}
}

// The code written is Go, formatted as gofmt leaves it.
func TestNotificationGoIsFormatted(t *testing.T) {
	if _, err := parser.ParseFile(token.NewFileSet(), notificationGo, notificationGoSrc, parser.ParseComments); err != nil {
		t.Fatal(err)
	}

	formatted, err := format.Source(notificationGoSrc)
	if err != nil {
		t.Fatal(err)
	}

	if string(formatted) != string(notificationGoSrc) {
		t.Error("notification.gen.go.tmpl is not gofmt's")
	}
}
