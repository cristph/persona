package nodekit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// CodexError is an app-server JSON-RPC failure.
type CodexError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *CodexError) Error() string { return fmt.Sprintf("codex: %s (%d)", e.Message, e.Code) }

// IsCodexArchivedError reports whether err is a Codex app-server JSON-RPC error indicating that the target thread
// is archived and must be unarchived before thread/resume can succeed.
func IsCodexArchivedError(err error) bool {
	var ce *CodexError
	if !errors.As(err, &ce) {
		return false
	}
	msg := strings.ToLower(ce.Message)
	if !strings.Contains(msg, "archived") || strings.Contains(msg, "not archived") {
		return false
	}
	return ce.Code == -32600 ||
		strings.Contains(msg, "is archived") ||
		strings.Contains(msg, "thread archived") ||
		strings.Contains(msg, "session archived")
}

// CodexTitleParams carries only a name. Session admission supplies the target.
type CodexTitleParams struct {
	Title string `json:"title"`
}

// CodexThreadTitle belongs to one live app-server connection. A scoped Persona session ID
// is never passed to Codex. No ownership state survives a resume.
type CodexThreadTitle struct {
	raw  string
	call func(context.Context, string, any, any) error
	mu   sync.Mutex
	last string
}

func NewCodexThreadTitle(raw string, call func(context.Context, string, any, any) error) *CodexThreadTitle {
	return &CodexThreadTitle{raw: raw, call: call}
}

// Set serializes only naming. The reader and turn delivery stay free while Codex answers.
func (t *CodexThreadTitle) Set(ctx context.Context, title string) error {
	if t == nil || t.raw == "" {
		return nil
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("a title is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	t.mu.Lock()
	defer t.mu.Unlock()
	var res struct {
		Thread struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"thread"`
	}
	if err := t.call(ctx, "thread/read", map[string]any{"threadId": t.raw, "includeTurns": false}, &res); err != nil {
		return err
	}
	if res.Thread.ID != t.raw || res.Thread.Name != t.last || res.Thread.Name == title {
		return nil // do not overwrite an existing name or a later edit in a different client
	}
	if err := t.call(ctx, "thread/name/set", map[string]any{"threadId": t.raw, "name": title}, nil); err != nil {
		return err
	}
	t.last = title
	return nil
}
