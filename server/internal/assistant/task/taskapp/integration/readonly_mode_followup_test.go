package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// readonlyModeStore keeps launch snapshots too, so a restarted hub still knows how each Agent was started.
type readonlyModeStore struct {
	*legacyFindingsStore
	custodyMu sync.Mutex
	custody   map[[2]string]db.CustodyRow
}

func (s *readonlyModeStore) PutCustody(_ context.Context, r db.CustodyRow) error {
	s.custodyMu.Lock()
	defer s.custodyMu.Unlock()
	key := [2]string{r.ChildMachine, r.ChildSession}
	if len(r.ResolvedLaunch) == 0 { // as the database's upsert does
		r.ResolvedLaunch = s.custody[key].ResolvedLaunch
	}
	s.custody[key] = r
	return nil
}

func (s *readonlyModeStore) Custody(_ context.Context, machine, session string) (*db.CustodyRow, error) {
	s.custodyMu.Lock()
	defer s.custodyMu.Unlock()
	if r, ok := s.custody[[2]string{machine, session}]; ok {
		return &r, nil
	}
	return nil, nil
}

type readonlyModeEnv struct {
	svc   *assistant.Service
	hub   *noReportChannelHub
	store *readonlyModeStore
}

func newReadonlyModeEnv(t *testing.T, mode string) *readonlyModeEnv {
	t.Helper()
	base := &readonlyFollowupHub{
		cleanupTestHub: &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")},
		items:          map[string][]proto.Item{"conv1": {{Role: "user", Kind: proto.KindText, Text: "Proceed"}}},
	}
	e := &readonlyModeEnv{
		hub: &noReportChannelHub{readonlyFollowupHub: base, launchers: []proto.Launcher{
			{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"},
		}},
		store: &readonlyModeStore{legacyFindingsStore: &legacyFindingsStore{dispositionTestStore: newDispositionTestStore()},
			custody: map[[2]string]db.CustodyRow{}},
	}
	if err := e.store.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "conv1", "tasks_kernel": true}); err != nil {
		t.Fatal(err)
	}
	e.restart()
	e.setMode(t, mode)
	return e
}

func (e *readonlyModeEnv) restart() {
	e.svc = newService(assistant.Options{
		Hub: e.hub,
		Devices: &noReportChannelDevices{legacyFindingsDevices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}),
			hub: e.hub.readonlyFollowupHub}, hub: e.hub},
		Store: func() assistant.Store { return e.store },
		Logf:  func(string, ...any) {},
	})
}

func (e *readonlyModeEnv) setMode(t *testing.T, mode string) {
	t.Helper()
	requireCleanupHTTP(t, e.svc, http.MethodPut, "/api/v1/assistant?manager=assistant", map[string]string{"readonly_mode": mode})
}

func (e *readonlyModeEnv) edit(sessionID string, change func(*proto.Session)) {
	h := e.hub.resumeFakeHub
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.sessions["box"] {
		if c := &h.sessions["box"][i]; c.SessionID == sessionID {
			change(c)
		}
	}
}

// stop ends the task's Agent the way a closed terminal does.
func (e *readonlyModeEnv) stop(sessionID string, cause proto.StopCause) {
	e.edit(sessionID, func(c *proto.Session) {
		c.Status, c.State, c.ReadOnlyReason, c.LastText = proto.StatusOffline, proto.StateOffline, "stopped", "Half done"
		c.Capabilities = &proto.SessionCapabilities{Read: true, Terminal: true, StopCause: cause}
		c.UpdatedAt = time.Now().UTC()
	})
}

func (e *readonlyModeEnv) start(n int) map[string]any {
	e.hub.wsMu.Lock()
	defer e.hub.wsMu.Unlock()
	return e.hub.backendStarts[n]
}

// readonlyFollowUps are the settings a read-only task starts and goes on under. An Agent that was enforced hands that
// on whatever the setting says now, and turning the protection back on reaches the next Agent.
var readonlyFollowUps = []struct {
	started, now string
	first, next  bool // enforced
}{
	{started: "sandbox", now: "sandbox", first: true, next: true},
	{started: "sandbox", now: "prompt", first: true, next: true},
	{started: "prompt", now: "sandbox", next: true},
	{started: "prompt", now: "prompt"},
}

func assertReadonlyStart(t *testing.T, what string, start map[string]any, enforced bool) {
	t.Helper()
	if flag, sent := start["enforce_readonly"]; sent != enforced || sent && flag != true {
		t.Errorf("%s: enforce_readonly = %v (sent %t), want enforced %t", what, flag, sent, enforced)
	}
}

// A message to a read-only task whose Agent stopped starts a replacement, and another one when that stops too. On
// instructions alone the new Agent has to be told it may not write: nothing else would say so (#46122).
func TestReadonlyReplacementFollowsReadonlyMode(t *testing.T) {
	for launcher, promptMode := range map[string]string{"claude": proto.ModeBypass, "codex": "default"} {
		for _, tc := range readonlyFollowUps {
			t.Run(launcher+"/"+tc.started+" then "+tc.now, func(t *testing.T) {
				t.Parallel()
				e := newReadonlyModeEnv(t, tc.started)
				todoID, sid := dispatchReadonlyTask(t, e.svc, e.hub, "Audit the build", launcher, nil)
				assertReadonlyStart(t, "first Agent", e.start(0), tc.first)
				e.setMode(t, tc.now)
				for n := 1; n <= 2; n++ {
					e.stop(sid, "")
					requireCleanupHTTP(t, e.svc, http.MethodPost, "/api/v1/assistant/conversations/conv1/route", map[string]string{"todo_id": todoID, "text": "Go on"})
					waitWorkspaceCond(t, "the replacement Agent to start", func() bool { return e.hub.cleanupStarts() == n+1 })
					sid = fmt.Sprintf("sess-fresh-%d", n+1)

					next, what := e.start(n), fmt.Sprintf("replacement %d", n)
					assertReadonlyStart(t, what, next, tc.next)
					if !tc.next && next["permission_mode"] != promptMode {
						t.Errorf("%s: permission_mode = %v, want %s as the first Agent had", what, next["permission_mode"], promptMode)
					}
					want := 1
					if tc.next {
						want = 0 // the guard holds: its first message stays as it was
					}
					prompt, _ := next["prompt"].(string)
					if got := strings.Count(prompt, prompts.RenderReadonlyTaskConstraint("English")); got != want {
						t.Errorf("%s: the message says it is read-only %d times, want %d: %q", what, got, want, prompt)
					}
				}
			})
		}
	}
}

// Continuing a timed-out read-only task resumes its own session, also after the hub restarted. The node keeps a
// session restricted once told to, so one wrong enforce_readonly would stay for good (#46122).
func TestReadonlyTimedOutContinueFollowsReadonlyMode(t *testing.T) {
	for _, launcher := range []string{"claude", "codex"} {
		for _, tc := range readonlyFollowUps {
			t.Run(launcher+"/"+tc.started+" then "+tc.now, func(t *testing.T) {
				t.Parallel()
				e := newReadonlyModeEnv(t, tc.started)
				todoID, sid := dispatchReadonlyTask(t, e.svc, e.hub, "Audit the build", launcher, nil)
				rows, err := e.store.ListTodoSupervision(t.Context())
				if err != nil || len(rows) != 1 {
					t.Fatalf("supervision rows = %+v, %v", rows, err)
				}
				rows[0].State = "timed_out"
				if err := e.store.PutTodoSupervision(t.Context(), rows[0]); err != nil {
					t.Fatal(err)
				}
				e.stop(sid, proto.StopTimeout)
				e.restart()
				e.setMode(t, tc.now)
				requireCleanupHTTP(t, e.svc, http.MethodPost, "/api/v1/todos/"+todoID+"/retry", nil)
				waitWorkspaceCond(t, "the session to resume", func() bool { return e.hub.cleanupStarts() == 2 })

				next := e.start(1)
				if next["resume_session_id"] != sid {
					t.Fatalf("continued %v, want the task's own session %s", next["resume_session_id"], sid)
				}
				assertReadonlyStart(t, "first Agent", e.start(0), tc.first)
				assertReadonlyStart(t, "resumed session", next, tc.next)
			})
		}
	}
}

// The receipt names the protection and the mode a read-only task really runs with, and says so when readonly won over
// full access (#46122).
func TestTaskPlanReceiptTellsHowReadonlyRuns(t *testing.T) {
	for _, tc := range []struct{ mode, launcher, label string }{
		{"sandbox", "claude", "[capability=readonly, readonly_mode=sandbox, permission_mode=default]"},
		{"sandbox", "codex", "[capability=readonly, readonly_mode=sandbox, permission_mode=plan]"},
		{"prompt", "claude", "[capability=readonly, readonly_mode=prompt, permission_mode=bypassPermissions]"},
		{"prompt", "codex", "[capability=readonly, readonly_mode=prompt, permission_mode=default]"},
	} {
		for _, asked := range []map[string]string{
			{"capability": "readonly"},
			{"capability": "full"},
			{"permission": "bypassPermissions"},
		} {
			t.Run(fmt.Sprint(tc.mode, "/", tc.launcher, "/", asked), func(t *testing.T) {
				t.Parallel()
				e := newReadonlyModeEnv(t, tc.mode)
				task := map[string]any{
					"title": "Audit the build", "goal": "Audit the target without modifying files", "role": "worker", "machine": "box",
					"cwd": "/code/app", "workspace": "none", "why": "box has the repository", "launcher": tc.launcher, "readonly": true,
					"prompt": "Inspect the repository read-only and summarize findings.", "done_when": []string{"Audit summary reported"},
				}
				var request string
				for k, v := range asked {
					task[k] = v
					request = k + ": " + v
				}
				receipt, err := runToolJSON(t, e.svc, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{task}})
				if err != nil {
					t.Fatalf("task_plan: %v (%s)", err, receipt)
				}
				if !strings.Contains(receipt, tc.label) {
					t.Errorf("receipt does not say %s:\n%s", tc.label, receipt)
				}
				told := strings.Contains(receipt, request) && strings.Contains(receipt, "readonly: false")
				if want := request != "capability: readonly"; told != want {
					t.Errorf("receipt says that readonly won over %s = %t, want %t:\n%s", request, told, want, receipt)
				}
				waitWorkspaceCond(t, "the Agent to start", func() bool { return e.hub.cleanupStarts() == 1 })
				assertReadonlyStart(t, "Agent", e.start(0), tc.mode == "sandbox")
			})
		}
	}
}

// An assistant that tries to widen its read-only task's Agent is told how the task gets write access (#46122).
func TestAgentModesOnReadonlyTaskNamesTheNextStep(t *testing.T) {
	e := newReadonlyModeEnv(t, "sandbox")
	_, sid := dispatchReadonlyTask(t, e.svc, e.hub, "Audit the build", "claude", nil)
	e.edit(sid, func(c *proto.Session) { c.PermissionMode = proto.ModePlan }) // what a node reports for an enforced start
	out, err := runToolJSON(t, e.svc, "conv1", "agent_modes", map[string]any{"machine": "box", "session_id": sid, "permission_mode": "bypassPermissions"})
	if err == nil {
		t.Fatalf("agent_modes changed a read-only task: %s", out)
	}
	for _, part := range []string{"read-only task", "continues", "readonly: false", "Nothing changed"} {
		if !strings.Contains(err.Error()+out, part) {
			t.Errorf("refusal %q (%s) does not mention %q", err, out, part)
		}
	}
}
