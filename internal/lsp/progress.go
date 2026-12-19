package lsp

import "sync"

const progressNotificationMethod = "$/progress"

const (
	workDoneProgressKindBegin  = "begin"
	workDoneProgressKindReport = "report"
	workDoneProgressKindEnd    = "end"
)

// WorkDoneProgressSupported reports whether the client negotiated
// window.workDoneProgress (or the value was force-set for tests).
func (s *Server) WorkDoneProgressSupported() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workDoneProgress
}

// SetWorkDoneProgress overrides the work-done progress flag. initialize sets it
// from capabilities.window.workDoneProgress; this helper is also useful for
// tests that force-enable progress notifications.
func (s *Server) SetWorkDoneProgress(enabled bool) {
	s.mu.Lock()
	s.workDoneProgress = enabled
	s.mu.Unlock()
}

// Progress is a single work-done progress stream identified by Token. All
// methods are safe for concurrent use; End is idempotent.
type Progress struct {
	s       *Server
	token   any
	enabled bool
	mu      sync.Mutex
	ended   bool
}

// BeginProgress starts a $/progress work-done stream. When the client has not
// advertised window.workDoneProgress, the returned Progress is a no-op.
func (s *Server) BeginProgress(token any, title, message string) *Progress {
	p := &Progress{
		s:       s,
		token:   token,
		enabled: s.WorkDoneProgressSupported(),
	}
	if !p.enabled {
		return p
	}
	p.send(WorkDoneProgressBegin{
		Kind:    workDoneProgressKindBegin,
		Title:   title,
		Message: message,
	})
	return p
}

func (p *Progress) send(value any) {
	if p == nil || p.s == nil || !p.enabled {
		return
	}
	if err := p.s.Notify(progressNotificationMethod, ProgressParams{
		Token: p.token,
		Value: value,
	}); err != nil {
		p.s.log.Error("lsp progress notification failed", "token", p.token, "err", err)
	}
}

// Report sends a $/progress report notification. Percentage is clamped to
// [0, 100] when provided.
func (p *Progress) Report(message string, percentage *int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended || !p.enabled {
		return
	}
	var pct *int
	if percentage != nil {
		v := *percentage
		if v < 0 {
			v = 0
		}
		if v > 100 {
			v = 100
		}
		pct = &v
	}
	p.send(WorkDoneProgressReport{
		Kind:       workDoneProgressKindReport,
		Message:    message,
		Percentage: pct,
	})
}

// End sends a $/progress end notification once. Subsequent calls are no-ops.
func (p *Progress) End(message string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended {
		return
	}
	p.ended = true
	if !p.enabled {
		return
	}
	p.send(WorkDoneProgressEnd{
		Kind:    workDoneProgressKindEnd,
		Message: message,
	})
}
