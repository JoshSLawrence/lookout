package logging

import (
	"bytes"
	"io"
)

// StdLog is the standard logger's output: w, without what package net/http
// quotes of bytes that come past the end of an answer, or on an idle connection.
// They may repeat a request, with its token. Requests that carry a client secret
// close their connection too, so it never gets that far.
func StdLog(w io.Writer) io.Writer { return stdLog{w} }

type stdLog struct{ w io.Writer }

// quoted is what comes before the bytes net/http quotes.
var quoted = []byte("Unsolicited response received on idle HTTP channel")

// Write implements io.Writer. The standard logger writes a whole entry at a time.
func (s stdLog) Write(p []byte) (int, error) {
	out := p
	if i := bytes.Index(p, quoted); i >= 0 {
		out = append(bytes.Clone(p[:i+len(quoted)]), '\n')
	}
	if _, err := s.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
