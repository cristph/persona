package modelpool

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// codexPathFake is a Codex session outside the app-server, which takes no permission change at all.
type codexPathFake struct {
	*liveModeUpdateFake
	keys []string
}

func (f *codexPathFake) HasCodexPath(string) bool { return true }

func (f *codexPathFake) Refuse(code, message string, data json.RawMessage) error {
	return &rpc.Error{Code: code, Message: message, Data: data}
}

func (f *codexPathFake) RefuseI18n(_ context.Context, code, key string, data json.RawMessage) error {
	f.keys = append(f.keys, key)
	return &rpc.Error{Code: code, Message: key, Data: data}
}

func TestUpdateModesExplainsOnlyReadonlyPermissionChanges(t *testing.T) {
	for _, tc := range []struct {
		name, mode, effort string
		readonly, explains bool
	}{
		{name: "read-only dispatch", mode: proto.ModeBypass, readonly: true, explains: true},
		{name: "read-only dispatch, effort alone", effort: "high", readonly: true},
		{name: "writable session", mode: proto.ModeBypass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &codexPathFake{liveModeUpdateFake: &liveModeUpdateFake{dispatchReadonly: tc.readonly}}
			err := UpdateModes(t.Context(), "s1", tc.mode, tc.effort, nil, nil, nil, nil, f)
			refused, ok := errors.AsType[*rpc.Error](err)
			if !ok || refused.Code != proto.CodeModesUnsupported || !strings.Contains(string(refused.Data), `"delivered":"none"`) {
				t.Fatalf("refusal = %#v, want %s with delivered none", err, proto.CodeModesUnsupported)
			}
			if got := refused.Message == "rpc-errors.session_modes_readonly"; got != tc.explains {
				t.Errorf("message = %q, want the read-only text %t", refused.Message, tc.explains)
			}
			if got := strings.Contains(string(refused.Data), `"dispatch_readonly":true`); got != tc.explains {
				t.Errorf("data = %s, want dispatch_readonly %t", refused.Data, tc.explains)
			}
		})
	}
}

// A guest keeps its own rule; a read-only dispatch is no longer blamed on it (#46122).
func TestRestartRefusalNamesItsReason(t *testing.T) {
	guest := errors.New("a guest conversation runs on Claude Code only")
	if err := RestartRefusal(true, guest); !errors.Is(err, guest) {
		t.Errorf("guest: %v", err)
	}
	if err := RestartRefusal(false, guest); err == nil || errors.Is(err, guest) || !strings.Contains(err.Error(), "read-only") || !strings.Contains(err.Error(), "readonly: false") {
		t.Errorf("read-only dispatch: %v, want its own reason and the next step", err)
	}
}
