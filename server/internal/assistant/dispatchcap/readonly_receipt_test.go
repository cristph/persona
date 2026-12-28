package dispatchcap

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The label shows the mode the Agent really runs in, never the plan value stored for older nodes (#46122).
func TestEchoTaskNamesReadonlyProtection(t *testing.T) {
	for _, tc := range []struct {
		name, runtime, setting, permission, want string
	}{
		{"claude by default", "claude", "", "bypassPermissions", " [capability=readonly, readonly_mode=sandbox, permission_mode=default]"},
		{"claude enforced", "claude", "sandbox", "bypassPermissions", " [capability=readonly, readonly_mode=sandbox, permission_mode=default]"},
		{"claude on instructions", "claude", "prompt", "bypassPermissions", " [capability=readonly, readonly_mode=prompt, permission_mode=bypassPermissions]"},
		{"claude not settled yet", "claude", "prompt", "default", " [capability=readonly, readonly_mode=prompt, permission_mode=bypassPermissions]"},
		{"codex enforced", "codex", "sandbox", "plan", " [capability=readonly, readonly_mode=sandbox, permission_mode=plan]"},
		{"codex on instructions", "codex", "prompt", "default", " [capability=readonly, readonly_mode=prompt, permission_mode=default]"},
		{"codex on instructions in plan", "codex", "prompt", "plan", " [capability=readonly, readonly_mode=prompt, permission_mode=plan]"},
		{"always enforced elsewhere", "agy", "prompt", "bypassPermissions", " [capability=readonly, readonly_mode=sandbox, permission_mode=plan]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := assistantwire.ResolvedLaunchWire{Runtime: tc.runtime, Capability: "readonly", LegacyMode: "plan", ReadonlyMode: tc.setting}
			if got := EchoTask(&r, tc.permission); got != tc.want {
				t.Errorf("EchoTask = %q, want %q", got, tc.want)
			}
		})
	}
	writable := assistantwire.ResolvedLaunchWire{Runtime: "claude", Capability: "full", ReadonlyMode: "prompt"}
	if got, want := EchoTask(&writable, "bypassPermissions"), " [capability=full, permission_mode=bypassPermissions]"; got != want {
		t.Errorf("a writable task's label = %q, want %q", got, want)
	}
}

func TestDroppedFullAccess(t *testing.T) {
	for _, tc := range []struct {
		name, capability, permission, request string
		readonly                              bool
	}{
		{name: "capability", readonly: true, capability: "full", request: "capability: full"},
		{name: "permission", readonly: true, capability: "readonly", permission: " bypassPermissions ", request: "permission: bypassPermissions"},
		{name: "both", readonly: true, capability: "full", permission: "bypassPermissions", request: "capability: full, permission: bypassPermissions"},
		{name: "nothing asked", readonly: true},
		{name: "narrower access", readonly: true, capability: "workspace", permission: "acceptEdits"},
		{name: "writable", capability: "full", permission: "bypassPermissions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				notes := DroppedFullAccess(lang, " Audit ", tc.readonly, tc.capability, tc.permission)
				if tc.request == "" {
					if len(notes) != 0 {
						t.Errorf("%s: notes = %q, want none", lang, notes)
					}
					continue
				}
				if len(notes) != 1 || !strings.HasPrefix(notes[0], "Audit") || !strings.Contains(notes[0], tc.request) || !strings.Contains(notes[0], "readonly: false") {
					t.Errorf("%s: notes = %q, want one naming the task, %q and readonly: false", lang, notes, tc.request)
				}
			}
		})
	}
}
