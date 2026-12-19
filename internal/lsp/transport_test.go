package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

func TestMessageReaderFraming(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []string
		wantErr error
	}{
		{
			name:  "crlf frame",
			input: "Content-Length: 2\r\n\r\n{}",
			want:  []string{"{}"},
		},
		{
			name:  "lf terminators",
			input: "Content-Length: 2\n\n{}",
			want:  []string{"{}"},
		},
		{
			name:  "case-insensitive header and extra content type",
			input: "content-length: 2\r\nContent-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n{}",
			want:  []string{"{}"},
		},
		{
			name:  "two frames back to back",
			input: "Content-Length: 2\r\n\r\n{}Content-Length: 7\r\n\r\n{\"a\":1}",
			want:  []string{"{}", `{"a":1}`},
		},
		{
			name:  "body containing header-like text is not parsed",
			input: "Content-Length: 21\r\n\r\nContent-Length: 1\r\n\r\n",
			want:  []string{"Content-Length: 1\r\n\r\n"},
		},
		{
			name:    "clean end of stream",
			input:   "",
			wantErr: io.EOF,
		},
		{
			name:    "truncated body",
			input:   "Content-Length: 10\r\n\r\n{}",
			wantErr: io.ErrUnexpectedEOF,
		},
		{
			name:    "truncated header",
			input:   "Content-Length: 2\r\n",
			wantErr: io.ErrUnexpectedEOF,
		},
		{
			name:    "negative content length",
			input:   "Content-Length: -1\r\n\r\n",
			wantErr: ErrInvalidHeader,
		},
		{
			name:    "non-numeric content length",
			input:   "Content-Length: abc\r\n\r\n{}",
			wantErr: ErrInvalidHeader,
		},
		{
			name:    "missing content length",
			input:   "Content-Type: application/json\r\n\r\n{}",
			wantErr: ErrInvalidHeader,
		},
		{
			name:    "header line without colon",
			input:   "Content-Length 2\r\n\r\n{}",
			wantErr: ErrInvalidHeader,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewMessageReader(strings.NewReader(tt.input))
			var got []string
			var err error
			for {
				var body []byte
				body, err = r.ReadMessage()
				if err != nil {
					break
				}
				got = append(got, string(body))
			}
			switch {
			case tt.wantErr == nil:
				if !errors.Is(err, io.EOF) {
					t.Fatalf("ReadMessage() error = %v, want io.EOF", err)
				}
			case tt.wantErr == io.ErrUnexpectedEOF:
				if !isEOF(err) {
					t.Fatalf("ReadMessage() error = %v, want end of stream", err)
				}
			case !errors.Is(err, tt.wantErr):
				t.Fatalf("ReadMessage() error = %v, want %v", err, tt.wantErr)
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Fatalf("bodies = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMessageReaderOversizedBodyIsDiscarded(t *testing.T) {
	const limit = 16
	big := strings.Repeat("x", limit+1)
	input := "Content-Length: 17\r\n\r\n" + big + "Content-Length: 2\r\n\r\n{}"

	r := NewMessageReader(strings.NewReader(input))
	r.maxSize = limit

	if _, err := r.ReadMessage(); !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("first ReadMessage() error = %v, want ErrMessageTooLarge", err)
	}
	body, err := r.ReadMessage()
	if err != nil {
		t.Fatalf("second ReadMessage() error = %v", err)
	}
	if string(body) != "{}" {
		t.Fatalf("second body = %q, want {}", body)
	}
}

func TestMessageReaderAcceptsLimitSize(t *testing.T) {
	const limit = 8
	input := "Content-Length: 8\r\n\r\n{\"a\":1} "
	r := NewMessageReader(strings.NewReader(input))
	r.maxSize = limit
	body, err := r.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage() error = %v", err)
	}
	if len(body) != limit {
		t.Fatalf("len(body) = %d, want %d", len(body), limit)
	}
}

func TestMessageWriterFrameFormat(t *testing.T) {
	var buf bytes.Buffer
	w := NewMessageWriter(&buf)
	if err := w.WriteMessage(map[string]any{"jsonrpc": "2.0", "id": 1, "result": nil}); err != nil {
		t.Fatalf("WriteMessage() error = %v", err)
	}
	body := `{"id":1,"jsonrpc":"2.0","result":null}`
	want := "Content-Length: 38\r\n\r\n" + body
	if buf.String() != want {
		t.Fatalf("frame = %q, want %q", buf.String(), want)
	}
}

func TestMessageWriterConcurrentWritesStayFramed(t *testing.T) {
	var buf bytes.Buffer
	w := NewMessageWriter(&buf)
	const workers, perWorker = 8, 50

	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range perWorker {
				msg := map[string]any{"jsonrpc": "2.0", "method": "log", "params": map[string]any{"w": i, "n": j, "text": strings.Repeat("ж", 64)}}
				if err := w.WriteMessage(msg); err != nil {
					t.Errorf("WriteMessage() error = %v", err)
				}
			}
		}()
	}
	wg.Wait()

	r := NewMessageReader(&buf)
	count := 0
	for {
		body, err := r.ReadMessage()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("ReadMessage() error = %v after %d messages", err, count)
		}
		var m map[string]any
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatalf("frame %d is not JSON: %v", count, err)
		}
		count++
	}
	if count != workers*perWorker {
		t.Fatalf("read %d messages, want %d", count, workers*perWorker)
	}
}
