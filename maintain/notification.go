package maintain

import (
	"bytes"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/MarkRosemaker/ordmap"
	"github.com/spf13/afero"
)

const (
	// asyncapiPath is a web app's socket, as its spec says.
	asyncapiPath = "api/asyncapi.json"

	// notificationGo is what sends the notification, beside the code
	// asyncapi-codegen generates for the socket.
	notificationGo = "pkg/ws/notification.gen.go"
)

var (
	// notificationSpec is the notification devtool keeps in the spec: its
	// schemas, its message and the operation sending it.
	//go:embed notification.json
	notificationSpec []byte

	//go:embed notification.gen.go.tmpl
	notificationGoSrc []byte
)

// object is a JSON object, its members in order, each left as it is written.
type object = ordmap.OrderedMap[string, jsontext.Value]

// settleNotifications keeps the standard notification in the spec of a web
// app with "notifications" set, and the code sending it, or removes that code
// once it is unset.
func settleNotifications(fs afero.Fs, w Webapp) error {
	if !w.Notifications {
		return removeGenerated(fs, notificationGo)
	}

	spec, err := afero.ReadFile(fs, asyncapiPath)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf(`%s: "notifications" is set, but there is no %s for the socket that carries them`, DefinitionPath, asyncapiPath)
	} else if err != nil {
		return err
	}

	kept, err := withNotification(spec)
	if err != nil {
		return fmt.Errorf("%s: %w", asyncapiPath, err)
	}

	if !sameJSON(kept, spec) {
		if err := afero.WriteFile(fs, asyncapiPath, kept, 0o644); err != nil {
			return err
		}
	}

	existing, err := afero.ReadFile(fs, notificationGo)
	if err == nil && !bytes.HasPrefix(existing, []byte(goGenerated)) {
		return fmt.Errorf("%s is the app's own: devtool writes it while \"notifications\" is set", notificationGo)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if bytes.Equal(existing, notificationGoSrc) {
		return nil
	}

	if err := fs.MkdirAll("pkg/ws", 0o755); err != nil {
		return err
	}

	return afero.WriteFile(fs, notificationGo, notificationGoSrc, 0o644)
}

// sameJSON reports whether a and b mean the same: members in any order,
// spaced in any way. The spec is left as asyncapi-flatten writes it, its own
// order and no final newline, where devtool's would say nothing more; else
// each rewrites what the other wrote.
func sameJSON(a, b []byte) bool {
	ca, cb := jsontext.Value(bytes.Clone(a)), jsontext.Value(bytes.Clone(b))

	return ca.Canonicalize() == nil && cb.Canonicalize() == nil && bytes.Equal(ca, cb)
}

// removeGenerated removes name where devtool wrote it.
func removeGenerated(fs afero.Fs, name string) error {
	b, err := afero.ReadFile(fs, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	if !bytes.HasPrefix(b, []byte(goGenerated)) {
		return nil
	}

	return fs.Remove(name)
}

// withNotification is spec with the standard notification: its schemas and
// message in the components, the message on the spec's one channel, and an
// operation sending it, unless one does already. All else stays as it is.
func withNotification(spec []byte) ([]byte, error) {
	var std struct {
		Schemas   object         `json:"schemas"`
		Message   jsontext.Value `json:"message"`
		Operation object         `json:"operation"`
	}
	if err := json.Unmarshal(notificationSpec, &std); err != nil {
		return nil, err
	}

	var doc object
	if err := json.Unmarshal(spec, &doc); err != nil {
		return nil, err
	}

	channels, err := member(doc, "channels")
	if err != nil {
		return nil, err
	}

	if len(channels) != 1 {
		return nil, fmt.Errorf("the notification goes on the socket's one channel, and there are %d", len(channels))
	}

	var channel string
	for name := range channels {
		channel = name
	}

	components, err := member(doc, "components")
	if err != nil {
		return nil, err
	}

	schemas, err := member(components, "schemas")
	if err != nil {
		return nil, err
	}

	for name, v := range std.Schemas.ByIndex() {
		put(schemas, name, v)
	}

	messages, err := member(components, "messages")
	if err != nil {
		return nil, err
	}

	put(messages, "notification", std.Message)

	on, err := member(channels, channel)
	if err != nil {
		return nil, err
	}

	onMessages, err := member(on, "messages")
	if err != nil {
		return nil, err
	}

	put(onMessages, "notification", ref("#/components/messages/notification"))

	operations, err := member(doc, "operations")
	if err != nil {
		return nil, err
	}

	if !sent(operations, channel) {
		op := std.Operation
		put(op, "channel", ref("#/channels/"+channel))
		put(op, "messages", must(json.Marshal([]map[string]string{{"$ref": "#/channels/" + channel + "/messages/notification"}})))
		put(operations, "sendNotification", must(json.Marshal(&op)))
	}

	for _, set := range []struct {
		in   object
		name string
		v    object
	}{
		{on, "messages", onMessages},
		{channels, channel, on},
		{components, "schemas", schemas},
		{components, "messages", messages},
		{doc, "channels", channels},
		{doc, "components", components},
		{doc, "operations", operations},
	} {
		put(set.in, set.name, must(json.Marshal(&set.v)))
	}

	out, err := json.Marshal(&doc, jsontext.WithIndent("  "))
	if err != nil {
		return nil, err
	}

	return append(out, '\n'), nil
}

// sent reports whether one of operations sends the notification on channel.
func sent(operations object, channel string) bool {
	for _, v := range operations {
		var op struct {
			Action  string `json:"action"`
			Channel struct {
				Ref string `json:"$ref"`
			} `json:"channel"`
			Messages []struct {
				Ref string `json:"$ref"`
			} `json:"messages"`
		}
		if json.Unmarshal(v.V, &op) != nil || op.Action != "send" || op.Channel.Ref != "#/channels/"+channel {
			continue
		}

		if slices.ContainsFunc(op.Messages, func(m struct {
			Ref string `json:"$ref"`
		},
		) bool {
			return m.Ref == "#/channels/"+channel+"/messages/notification"
		}) {
			return true
		}
	}

	return false
}

// member is the object at name in o, empty where o has none.
func member(o object, name string) (object, error) {
	v, ok := o[name]
	if !ok {
		return object{}, nil
	}

	var m object
	if err := json.Unmarshal(v.V, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}

	if m == nil {
		m = object{}
	}

	return m, nil
}

// put sets name in o to v, in its place where o has it, else last.
func put(o object, name string, v jsontext.Value) {
	if had, ok := o[name]; ok {
		had.V = v
		o[name] = had

		return
	}

	o.Set(name, v)
}

// ref is a JSON reference to at.
func ref(at string) jsontext.Value {
	return must(json.Marshal(map[string]string{"$ref": at}))
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}

	return v
}
