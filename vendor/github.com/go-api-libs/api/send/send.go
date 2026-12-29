// Package send sets the body of a request a generated client sends, written as the request is sent, through a pipe,
// so that nothing of it is held whole in memory. Where the body can be written again, the request also gets a
// GetBody that writes it afresh, so that Go's transport can send the request again on a new connection where the
// server never acted on it, as after a server's GOAWAY.
package send

import (
	"encoding/json/v2"
	"io"
	"mime/multipart"
	"net/http"
)

// JSON sets req to send v as JSON, encoded with opts as req is sent, and gives req a GetBody that encodes v again.
// v must not change until the response is back. The caller sets the Content-Type, and closes req.Body once the
// response is back, so that an encoder the server never read to the end stops.
func JSON(req *http.Request, v any, opts ...json.Options) {
	open := func() io.ReadCloser {
		pr, pw := io.Pipe()

		go func() { pw.CloseWithError(json.MarshalWrite(pw, v, opts...)) }()

		return pr
	}

	req.Body, req.ContentLength = open(), -1
	req.GetBody = func() (io.ReadCloser, error) { return open(), nil }
}

// Form sets req to send body as a multipart form, which write writes as req is sent, and its Content-Type. Where
// every file of body, as files finds them, can be read again from where it is now, req also gets a GetBody; then each
// send reads the files afresh, from where they were, and leaves them there. A file that can be read only once is read
// as req is sent, and req gets no GetBody. files may be nil for a form with no file. The caller closes req.Body once
// the response is back, so that a writer the server never read to the end stops.
func Form[T any](req *http.Request, body T, files func(*T) []*io.Reader, write func(*multipart.Writer, T) error) {
	boundary := multipart.NewWriter(nil).Boundary() // the same for every send, as Content-Type says

	open := func(body T) io.ReadCloser {
		pr, pw := io.Pipe()
		form := multipart.NewWriter(pw)
		_ = form.SetBoundary(boundary) // one a multipart.Writer made, so valid

		go func() { pw.CloseWithError(write(form, body)) }()

		return pr
	}

	if req.Header == nil {
		req.Header = http.Header{}
	}

	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.ContentLength = -1

	again, ok := reread(body, files)
	if !ok {
		req.Body = open(body)
		return
	}

	req.Body = open(again())
	req.GetBody = func() (io.ReadCloser, error) { return open(again()), nil }
}

// reread returns a function that gives a copy of body whose files read afresh what each holds now, if every file, as
// files finds them, can be read so: one that is nil, or an io.ReaderAt and io.Seeker, as a *bytes.Reader or an
// *os.File is. Each copy reads its own sections, so that one send cannot move what another reads.
func reread[T any](body T, files func(*T) []*io.Reader) (func() T, bool) {
	if files == nil {
		return func() T { return body }, true
	}

	type section struct {
		r         io.ReaderAt
		off, size int64
	}

	refs := files(&body)
	sections := make([]*section, len(refs))

	for i, ref := range refs {
		if *ref == nil {
			continue
		}

		r, ok := (*ref).(interface {
			io.ReaderAt
			io.Seeker
		})
		if !ok {
			return nil, false
		}

		off, err := r.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, false
		}

		end, err := r.Seek(0, io.SeekEnd)
		if _, errBack := r.Seek(off, io.SeekStart); err != nil || errBack != nil {
			return nil, false
		}

		sections[i] = &section{r: r, off: off, size: end - off}
	}

	return func() T {
		again := body
		for i, ref := range files(&again) {
			if s := sections[i]; s != nil {
				*ref = io.NewSectionReader(s.r, s.off, s.size)
			}
		}

		return again
	}, true
}
