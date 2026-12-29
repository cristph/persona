//go:build !windows

package planstarttest_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// appAnswer is the hub's answer to an app that reads lang.
type appAnswer struct {
	*httptest.ResponseRecorder
	lang i18n.Lang
}

func (a appAnswer) Lang() i18n.Lang { return a.lang }

// Picking Full access for a read-only dispatch is refused before anything restarts or a model picked with it is applied,
// also once the session stopped, when the pick would only be kept for its next start. The person reads why, and how the
// task gets write access, also in an app, where the hub words the refusal by its data (#46122).
func TestReadonlyModeSwitchNamesTheNextStep(t *testing.T) {
	const id = "14141414-1414-4141-8141-141414141414"
	var mu sync.Mutex
	stored := json.RawMessage(`{}`)
	manager := func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		if method == "state.load" {
			return map[string]any{"sessions": map[string]json.RawMessage{id: stored}}, nil
		}
		return map[string]any{"ok": true}, nil
	}
	h := newPlanTestHarnessWithEvents(t, "2.1.332", "", manager, func(event string, raw json.RawMessage) {
		var put struct {
			State json.RawMessage `json:"state"`
		}
		if event == "state.put" && json.Unmarshal(raw, &put) == nil {
			mu.Lock()
			defer mu.Unlock()
			stored = put.State
		}
	})
	keep := func() (now struct {
		AppMode string `json:"app_mode"`
		Model   string `json:"model"`
	}) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.Unmarshal(stored, &now)
		return now
	}
	h.call(t, "session.start", map[string]any{"session_id": id, "cwd": h.herdr.cwd, "launcher": "claude",
		"permission_mode": proto.ModeBypass, "enforce_readonly": true})
	h.herdr.waitResumeArgv(t)
	started, was := h.herdr.lastTypedCommand(), keep()
	if was.AppMode != proto.ModePlan {
		t.Fatalf("stored mode = %q, want the plan value older nodes read", was.AppMode)
	}
	for _, state := range []string{"running", "stopped"} {
		if state == "stopped" {
			h.call(t, "session.close", map[string]any{"session_id": id})
		}
		for _, pick := range []map[string]any{
			{"session_id": id, "permission_mode": proto.ModeBypass},
			{"session_id": id, "permission_mode": proto.ModeBypass, "model": "opus"},
		} {
			err := h.callError(t, "session.modes", pick)
			refused, ok := errors.AsType[*rpc.Error](err)
			if !ok || refused.Code != proto.CodeModesUnsupported {
				t.Fatalf("%s, %v: %v, want %s", state, pick, err, proto.CodeModesUnsupported)
			}
			assertReadonlyRefusalTold(t, refused)
			if now := keep(); now != was {
				t.Errorf("%s, %v: stored mode and model = %v, want %v as before", state, pick, now, was)
			}
		}
	}
	if now := h.herdr.lastTypedCommand(); now != started {
		t.Errorf("a refused pick typed %q", now)
	}
}

// assertReadonlyRefusalTold checks the node's refusal and what the hub makes of it: the phone apps show user_message
// and drop the rest.
func assertReadonlyRefusalTold(t *testing.T, refused *rpc.Error) {
	t.Helper()
	if want := i18n.T(i18n.From(t.Context()), "rpc-errors.session_modes_readonly"); refused.Message != want {
		t.Errorf("message = %q, want %q", refused.Message, want)
	}
	for _, part := range []string{`"delivered":"none"`, `"reason":"session_modes_unavailable"`} {
		if !strings.Contains(string(refused.Data), part) {
			t.Errorf("data = %s, want it to keep %s", refused.Data, part)
		}
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		answer := appAnswer{httptest.NewRecorder(), lang}
		apierr.Call(answer, refused)
		var body struct {
			Error       string `json:"error"`
			UserMessage string `json:"user_message"`
		}
		if err := json.Unmarshal(answer.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if want := i18n.T(lang, "rpc-errors.session_modes_readonly"); body.Error != want || body.UserMessage != want {
			t.Errorf("the hub answers %q and user_message %q in %s, want %q in both", body.Error, body.UserMessage, lang, want)
		}
	}
}
