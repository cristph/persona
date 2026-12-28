//go:build !windows

package planstarttest_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// Picking Full access for a read-only dispatch is refused before anything restarts. The person reads why, and how the
// task gets write access, also in an app, where the hub words the refusal by its data (#46122).
func TestReadonlyModeSwitchNamesTheNextStep(t *testing.T) {
	const id = "14141414-1414-4141-8141-141414141414"
	h := newPlanTestHarness(t, "2.1.332", "")
	h.call(t, "session.start", map[string]any{"session_id": id, "cwd": h.herdr.cwd, "launcher": "claude",
		"permission_mode": proto.ModeBypass, "enforce_readonly": true})
	h.herdr.waitResumeArgv(t)
	started := h.herdr.lastTypedCommand()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := h.peer.Call(ctx, "session.modes", map[string]any{"session_id": id, "permission_mode": proto.ModeBypass}, nil)
	refused, ok := errors.AsType[*rpc.Error](err)
	if !ok || refused.Code != proto.CodeModesUnsupported {
		t.Fatalf("full access: %v, want %s", err, proto.CodeModesUnsupported)
	}
	if want := i18n.T(i18n.From(ctx), "rpc-errors.session_modes_readonly"); refused.Message != want {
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
		var body struct{ Error string }
		if err := json.Unmarshal(answer.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if want := i18n.T(lang, "rpc-errors.session_modes_readonly"); body.Error != want {
			t.Errorf("the hub answers %q in %s, want %q", body.Error, lang, want)
		}
	}
	if now := h.herdr.lastTypedCommand(); now != started {
		t.Errorf("the refused pick typed %q", now)
	}
}
