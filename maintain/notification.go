package maintain

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/MarkRosemaker/asyncapi"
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

	if !bytes.Equal(kept, spec) {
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
// message in the components, set over the app's of those names in their
// place, the message on the spec's one channel, and an operation sending it,
// unless one does already. The spec is read and written by the asyncapi
// library, as asyncapi-flatten reads and writes it, so the two write the same.
func withNotification(spec []byte) ([]byte, error) {
	std, err := asyncapi.LoadFromDataJSON(notificationSpec)
	if err != nil {
		return nil, fmt.Errorf("devtool's notification.json: %w", err)
	}

	doc, err := asyncapi.LoadFromDataJSON(spec)
	if err != nil {
		return nil, err
	}

	if len(doc.Channels) != 1 {
		return nil, fmt.Errorf("the notification goes on the socket's one channel, and there are %d", len(doc.Channels))
	}

	var (
		name    string
		channel *asyncapi.Channel
	)
	for n, c := range doc.Channels {
		name, channel = n, c.Value
	}

	if channel == nil {
		return nil, fmt.Errorf("channels.%s: no channel", name)
	}

	for n, s := range std.Components.Schemas.ByIndex() {
		if had, ok := doc.Components.Schemas[n]; ok {
			had.Value, had.Ref = s.Value, s.Ref
		} else {
			doc.Components.Schemas.Set(n, s)
		}
	}

	putMessage(&doc.Components.Messages, "notification", std.Components.Messages["notification"])
	putMessage(&channel.Messages, "notification", &asyncapi.MessageRef{Ref: ref("#/components/messages/notification")})

	if !sent(doc.Operations, name) {
		op := *std.Operations["sendNotification"].Value
		op.Channel = &asyncapi.ChannelRef{Ref: ref("#/channels/" + name)}
		op.Messages = asyncapi.MessageRefList{{Ref: ref("#/channels/" + name + "/messages/notification")}}
		doc.Operations.Set("sendNotification", &asyncapi.OperationRef{Value: &op})
	}

	var out bytes.Buffer
	if err := doc.WriteJSON(&out); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

// putMessage sets name in ms to m, in its place where ms has it, else last.
func putMessage(ms *asyncapi.Messages, name string, m *asyncapi.MessageRef) {
	if had, ok := (*ms)[name]; ok {
		had.Value, had.Ref = m.Value, m.Ref

		return
	}

	ms.Set(name, m)
}

// sent reports whether one of operations sends the notification on channel.
func sent(operations asyncapi.Operations, channel string) bool {
	for _, o := range operations {
		op := o.Value
		if op == nil || op.Action != asyncapi.OperationActionSend || op.Channel == nil || op.Channel.Ref == nil ||
			op.Channel.Ref.Identifier != "#/channels/"+channel {
			continue
		}

		if slices.ContainsFunc(op.Messages, func(m *asyncapi.MessageRef) bool {
			return m.Ref != nil && m.Ref.Identifier == "#/channels/"+channel+"/messages/notification"
		}) {
			return true
		}
	}

	return false
}

// ref is a JSON reference to at.
func ref(at string) *asyncapi.Reference {
	return &asyncapi.Reference{Identifier: at}
}
