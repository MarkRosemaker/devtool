package send

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"sync/atomic"

	"github.com/MarkRosemaker/cassette"
)

// Reader sets req to send what r holds from where it is now, as it is. Its Content-Length is known where r is an
// io.ReaderAt and io.Seeker, as a *bytes.Reader or an *os.File is, or a *bytes.Buffer, or has it from [WithLength].
// One that can be read again also gives req a GetBody and is left where it was. The caller sets the Content-Type, and
// closes req.Body once the response is back, after which r is read no more. Nothing closes r.
func Reader(req *http.Request, r io.Reader) {
	length := int64(-1)
	if s, ok := r.(*sized); ok {
		r, length = s.Reader, s.length
	}

	if b, ok := r.(*bytes.Buffer); ok {
		r = bytes.NewReader(b.Bytes())
	}

	again, ok := sectionOf(r)
	if ok && again.size == 0 {
		// a file of no size may be a device or the like, which has more to read
		if _, ok = r.(*os.File); !ok {
			length = 0
		}

		ok = false
	}

	if length == 0 {
		req.Body, req.ContentLength = http.NoBody, 0
		req.GetBody = func() (io.ReadCloser, error) { return http.NoBody, nil }

		return
	}

	if ok {
		if length < 0 {
			length = again.size
		}

		open := func() io.ReadCloser { return &raw{r: io.NewSectionReader(again.r, again.off, length)} }
		req.Body, req.ContentLength = open(), length
		req.GetBody = func() (io.ReadCloser, error) { return open(), nil }

		return
	}

	if length < 0 {
		// 0 with a body is a length net/http does not know
		req.Body, req.ContentLength = &raw{r: r}, 0
		return
	}

	req.Body, req.ContentLength = &raw{r: io.LimitReader(r, length)}, length
}

// WithLength returns r for [Reader] to send as length bytes, for an API that wants the Content-Length of a body whose
// length r does not tell, as that of another response's body. A negative length is an unknown one.
func WithLength(r io.Reader, length int64) io.Reader {
	if length < 0 {
		return r
	}

	return &sized{Reader: r, length: length}
}

// Record is [cassette.NewRequest], but for a body [Reader] set, which it neither reads nor records, text or not.
func Record(req *http.Request) (cassette.Request, error) {
	if _, ok := req.Body.(*raw); !ok {
		return cassette.NewRequest(req)
	}

	bodiless := *req
	bodiless.Body = nil

	rec, err := cassette.NewRequest(&bodiless)
	rec.BodyOmitted = true

	return rec, err
}

// sized is a reader whose length the caller gave.
type sized struct {
	io.Reader
	length int64
}

// raw is the body Reader sets. It stops reading r once closed, as a transport may still try to.
type raw struct {
	r      io.Reader
	closed atomic.Bool
}

func (b *raw) Read(p []byte) (int, error) {
	if b.closed.Load() {
		return 0, http.ErrBodyReadAfterClose
	}

	return b.r.Read(p)
}

func (b *raw) Close() error {
	b.closed.Store(true)
	return nil
}

// section is what a reader that can be read again holds, from where it is.
type section struct {
	r         io.ReaderAt
	off, size int64
}

// sectionOf returns what r holds from where it is, which it leaves it at, if r can be read again.
func sectionOf(r io.Reader) (*section, bool) {
	rs, ok := r.(interface {
		io.ReaderAt
		io.Seeker
	})
	if !ok {
		return nil, false
	}

	off, err := rs.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, false
	}

	end, err := rs.Seek(0, io.SeekEnd)
	if _, errBack := rs.Seek(off, io.SeekStart); err != nil || errBack != nil {
		return nil, false
	}

	return &section{r: rs, off: off, size: end - off}, true
}
