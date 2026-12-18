package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
)

// MaxMessageSize is the largest message body accepted from the client.
const MaxMessageSize = 64 << 20

var (
	// ErrInvalidHeader reports a malformed header block or Content-Length.
	// The body length is unknown, so the stream cannot be resynchronized.
	ErrInvalidHeader = errors.New("invalid message header")

	// ErrMessageTooLarge reports a body above the size limit. The body is
	// discarded, so reading can continue with the next message.
	ErrMessageTooLarge = errors.New("message too large")
)

// MessageReader reads base-protocol frames: a header block terminated by
// an empty line, followed by exactly Content-Length bytes of JSON.
type MessageReader struct {
	br      *bufio.Reader
	tp      *textproto.Reader
	maxSize int64
}

// NewMessageReader returns a MessageReader over r.
func NewMessageReader(r io.Reader) *MessageReader {
	br := bufio.NewReader(r)
	return &MessageReader{br: br, tp: textproto.NewReader(br), maxSize: MaxMessageSize}
}

// ReadMessage returns the next message body. Header names are matched
// case-insensitively and both "\r\n" and "\n" line endings are accepted.
// The end of the stream is reported as io.EOF or io.ErrUnexpectedEOF;
// callers should treat both as the end of input.
func (r *MessageReader) ReadMessage() ([]byte, error) {
	header, err := r.tp.ReadMIMEHeader()
	if err != nil {
		if isEOF(err) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidHeader, err)
	}
	values := header["Content-Length"]
	if len(values) == 0 {
		return nil, fmt.Errorf("%w: missing Content-Length", ErrInvalidHeader)
	}
	n, err := strconv.ParseInt(strings.TrimSpace(values[0]), 10, 64)
	if err != nil || n < 0 {
		return nil, fmt.Errorf("%w: Content-Length %q", ErrInvalidHeader, values[0])
	}
	if n > r.maxSize {
		if _, err := io.CopyN(io.Discard, r.br, n); err != nil {
			return nil, unexpectedEOF(err)
		}
		return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrMessageTooLarge, n, r.maxSize)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r.br, body); err != nil {
		return nil, unexpectedEOF(err)
	}
	return body, nil
}

// MessageWriter writes base-protocol frames. Writes are serialized, so
// several goroutines may share one MessageWriter.
type MessageWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// NewMessageWriter returns a MessageWriter that writes to w.
func NewMessageWriter(w io.Writer) *MessageWriter {
	return &MessageWriter{w: w}
}

// WriteMessage marshals msg as JSON and writes it as one frame in a
// single Write call.
func (w *MessageWriter) WriteMessage(msg any) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	frame := fmt.Appendf(nil, "Content-Length: %d\r\n\r\n", len(body))
	frame = append(frame, body...)

	w.mu.Lock()
	defer w.mu.Unlock()
	_, err = w.w.Write(frame)
	return err
}

func isEOF(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func unexpectedEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
