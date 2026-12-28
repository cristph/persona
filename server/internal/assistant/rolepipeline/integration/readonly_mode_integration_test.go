package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/dispatchcap"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// readonlyRoles end in what they are: an "ro" role is read-only itself, an "rw" one only on a review stage.
var readonlyRoles = map[string]assistantwire.ModelTier{
	"dev":       {Launcher: "claude", DisplayName: "Developer"},
	"claude-ro": {Launcher: "claude", DisplayName: "Claude reviewer", Readonly: true},
	"claude-rw": {Launcher: "claude", DisplayName: "Claude developer"},
	"codex-ro":  {Launcher: "codex", DisplayName: "Codex reviewer", Readonly: true},
	"codex-rw":  {Launcher: "codex", DisplayName: "Codex developer"},
}

func newReadonlyModeEnv(t *testing.T, mode string) *rolePermEnv {
	t.Helper()
	env := newRolePermEnv(t, dispatchcap.TierFullAccess, readonlyRoles, nil)
	env.hub.mu.Lock()
	env.hub.codexLauncher = true
	env.hub.mu.Unlock()
	if mode != "" {
		env.setReadonlyMode(t, mode)
	}
	return env
}

// setReadonlyMode is the owner's edit in Settings.
func (e *rolePermEnv) setReadonlyMode(t *testing.T, mode string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(`{"readonly_mode":"`+mode+`"}`))
	req.Header.Set(assistantwire.ManagerHeader, "assistant")
	req.Header.Set(assistantwire.RoleHeader, "full")
	w := httptest.NewRecorder()
	e.svc.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("set readonly_mode %s: %d %s", mode, w.Code, w.Body)
	}
}

func (e *rolePermEnv) startPipeline(t *testing.T, stages ...map[string]any) {
	t.Helper()
	e.start(e.planPipeline(t, stages...))
}

func (e *rolePermEnv) planPipeline(t *testing.T, stages ...map[string]any) string {
	t.Helper()
	return e.plan(t, "conv1", map[string]any{
		"title": "Reviewed work", "readonly": false, "role": "worker", "machine": "box", "cwd": "/code/app",
		"workspace": "none", "why": "box has the repo", "user_requested": true, "prompt": "Investigate, implement, and review.",
		"done_when":     []string{"Fixed and reviewed"},
		"role_pipeline": map[string]any{"enabled": true, "stages": stages},
	})
}

// readonlyStage is a stage of role that is read-only: by the role itself, or by its review kind.
func readonlyStage(role, prompt string) map[string]any {
	stage := map[string]any{"role": "@" + role, "prompt": prompt}
	if !readonlyRoles[role].Readonly {
		stage["kind"] = "review"
	}
	return stage
}

// readonlyReport ends a stage of role: a review passes a commit, any other read-only stage hands on what it found.
func readonlyReport(role string) map[string]any {
	report := map[string]any{"kind": "done", "text": "Looked into it.", "findings": []string{}}
	if readonlyRoles[role].Readonly {
		report["artifact_ref"] = "findings.md"
	} else {
		report["head"], report["verdict"] = strings.Repeat("a", 40), "pass"
	}
	return report
}

// waitStage returns the start parameters of the n-th Agent (from 1) once the task links it.
func (e *rolePermEnv) waitStage(t *testing.T, n int) map[string]any {
	t.Helper()
	e.hub.waitStarts(t, n)
	waitLinkedSession(t, e.svc, e.hub, "rp-sess-"+string(rune('0'+n)))
	return e.hub.startAt(n - 1)
}

func assertReadonlyStage(t *testing.T, stage string, start map[string]any, enforced bool, wantMode string) {
	t.Helper()
	flag, sent := start["enforce_readonly"]
	if sent != enforced || sent && flag != true || start["permission_mode"] != wantMode {
		t.Errorf("%s: enforce_readonly = %v, permission_mode = %v, want enforced %t in %s", stage, flag, start["permission_mode"], enforced, wantMode)
	}
	if prompt, _ := start["prompt"].(string); !strings.Contains(prompt, "Read only. Do not edit files or commit.") {
		t.Errorf("%s: the message does not say the stage is read-only: %q", stage, prompt)
	}
}

// A read-only stage starts as a plain read-only task of the same role does, whether it opens the pipeline or follows
// a writable stage (#46122).
func TestReadonlyStagesFollowReadonlyMode(t *testing.T) {
	for _, tc := range []struct {
		mode, role  string
		enforced    bool
		first, next string // permission_mode of the first stage and of a later one
	}{
		{mode: "", role: "claude-ro", enforced: true, first: proto.ModeBypass, next: proto.ModePlan},
		{mode: "sandbox", role: "claude-ro", enforced: true, first: proto.ModeBypass, next: proto.ModePlan},
		{mode: "sandbox", role: "claude-rw", enforced: true, first: proto.ModeBypass, next: proto.ModePlan},
		{mode: "sandbox", role: "codex-ro", enforced: true, first: proto.ModePlan, next: proto.ModePlan},
		{mode: "sandbox", role: "codex-rw", enforced: true, first: proto.ModePlan, next: proto.ModePlan},
		{mode: "prompt", role: "claude-ro", first: proto.ModeBypass, next: proto.ModeBypass},
		{mode: "prompt", role: "claude-rw", first: proto.ModeBypass, next: proto.ModeBypass},
		{mode: "prompt", role: "codex-ro", first: proto.ModePlan, next: proto.ModePlan},
		{mode: "prompt", role: "codex-rw", first: "default", next: "default"},
	} {
		t.Run(tc.mode+"/"+tc.role, func(t *testing.T) {
			t.Parallel()
			env := newReadonlyModeEnv(t, tc.mode)
			env.startPipeline(t,
				readonlyStage(tc.role, "Look into the bug."),
				map[string]any{"role": "@dev", "prompt": "Implement the fix."},
				readonlyStage(tc.role, "Review the fix."),
			)
			first := env.waitStage(t, 1)
			env.reportStageDone(t, "rp-sess-1", readonlyReport(tc.role))
			writer := env.waitStage(t, 2)
			env.reportStageDone(t, "rp-sess-2", map[string]any{"kind": "done", "text": "Fix implemented.", "head": strings.Repeat("b", 40), "findings": []string{}})
			next := env.waitStage(t, 3)

			assertReadonlyStage(t, "first stage", first, tc.enforced, tc.first)
			assertReadonlyStage(t, "later stage", next, tc.enforced, tc.next)
			if writer["readonly"] == true || writer["enforce_readonly"] == true || writer["permission_mode"] != proto.ModeBypass {
				t.Errorf("writable stage = %v, want it to keep the task's full access", writer)
			}
		})
	}
}

// A read-only stage that waited in the queue for its computer follows the setting when it starts at last (#46122).
func TestQueuedReadonlyStageFollowsReadonlyMode(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		enforced bool
	}{{mode: "sandbox", enforced: true}, {mode: "prompt"}} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			env := newReadonlyModeEnv(t, tc.mode)
			env.hub.startReceipts = true
			env.st.planSaved = func() {
				env.setBoxOffline(true)
				env.svc.NodeDetached("box")
			}
			env.waitQueued(t, env.planPipeline(t, readonlyStage("claude-ro", "Look into the bug.")))
			if n := env.hub.startCount(); n != 0 {
				t.Fatalf("%d Agents started on an offline computer", n)
			}
			env.setBoxOffline(false)
			env.svc.NodeConnected(t.Context(), "box")
			assertReadonlyStage(t, "queued stage", env.waitStage(t, 1), tc.enforced, proto.ModeBypass)
		})
	}
}

// waitQueued returns once the store holds the plan's only task as queued.
func (e *rolePermEnv) waitQueued(t *testing.T, planID string) {
	t.Helper()
	tick, timeout := time.NewTicker(5*time.Millisecond), time.NewTimer(5*time.Second)
	defer tick.Stop()
	defer timeout.Stop()
	for {
		row, err := e.st.TaskPlan(t.Context(), planID)
		if err != nil {
			t.Fatal(err)
		}
		var tasks []assistant.PlanTask
		if err := json.Unmarshal(row.Tasks, &tasks); err != nil {
			t.Fatal(err)
		}
		if tasks[0].Queue != nil {
			return
		}
		select {
		case <-tick.C:
		case <-timeout.C:
			t.Fatalf("the task was never queued: %s", row.Tasks)
		}
	}
}

func (e *rolePermEnv) setBoxOffline(offline bool) {
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	e.hub.boxOffline = offline
}

// Each parallel review seat follows the setting on its own launcher (#46122).
func TestParallelReviewSeatsFollowReadonlyMode(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		enforced bool
		modes    map[string]string // by launcher
	}{
		{mode: "sandbox", enforced: true, modes: map[string]string{"claude": proto.ModePlan, "codex": proto.ModePlan}},
		{mode: "prompt", modes: map[string]string{"claude": proto.ModeBypass, "codex": "default"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			env := newReadonlyModeEnv(t, tc.mode)
			env.startPipeline(t,
				map[string]any{"role": "@dev", "kind": "implement", "prompt": "Implement the fix."},
				map[string]any{"role": "@claude-ro", "kind": "verify", "prompt": "Verify the fix.", "parallel_roles": []string{"@claude-ro", "@codex-rw"}},
			)
			env.waitStage(t, 1)
			env.reportStageDone(t, "rp-sess-1", map[string]any{"kind": "done", "text": "Fix implemented.", "head": strings.Repeat("b", 40), "findings": []string{}})
			env.hub.waitStarts(t, 3)
			seen := map[string]bool{}
			for i := 1; i < 3; i++ {
				start := env.hub.startAt(i)
				launcher, _ := start["launcher"].(string)
				seen[launcher] = true
				flag, sent := start["enforce_readonly"]
				if sent != tc.enforced || sent && flag != true || start["permission_mode"] != tc.modes[launcher] {
					t.Errorf("%s seat: enforce_readonly = %v, permission_mode = %v, want enforced %t in %s", launcher, flag, start["permission_mode"], tc.enforced, tc.modes[launcher])
				}
				if prompt, _ := start["prompt"].(string); !strings.Contains(prompt, "never edit files") {
					t.Errorf("%s seat: the message does not say the seat is read-only: %q", launcher, prompt)
				}
			}
			if !seen["claude"] || !seen["codex"] {
				t.Errorf("seats started on %v, want one per launcher", seen)
			}
		})
	}
}

// Two read-only stages of one role share a session. One that runs on instructions alone cannot gain the guard, so
// turning the protection back on in between starts the next stage on its own enforced Agent (#46122).
func TestReadonlyStageLeavesAnUnguardedSessionOnceProtectionIsBack(t *testing.T) {
	for _, tc := range []struct {
		first, then string
		reused      bool
	}{
		{first: "prompt", then: "prompt", reused: true},
		{first: "sandbox", then: "sandbox", reused: true},
		{first: "sandbox", then: "prompt", reused: true}, // a running Agent keeps its guard
		{first: "prompt", then: "sandbox"},
	} {
		t.Run(tc.first+" then "+tc.then, func(t *testing.T) {
			t.Parallel()
			env := newReadonlyModeEnv(t, tc.first)
			env.startPipeline(t, readonlyStage("claude-ro", "Look into the bug."), readonlyStage("claude-ro", "Check the findings."))
			env.waitStage(t, 1)
			env.setReadonlyMode(t, tc.then)
			env.reportStageDone(t, "rp-sess-1", readonlyReport("claude-ro"))
			if !tc.reused {
				assertReadonlyStage(t, "second stage", env.waitStage(t, 2), true, proto.ModePlan)
				return
			}
			waitStageMessage(t, env, "rp-sess-1", "Check the findings.")
			if n := env.hub.startCount(); n != 1 {
				t.Errorf("%d Agents started, want the running one to take the second stage", n)
			}
		})
	}
}

func waitStageMessage(t *testing.T, env *rolePermEnv, session, text string) {
	t.Helper()
	tick, timeout := time.NewTicker(5*time.Millisecond), time.NewTimer(5*time.Second)
	defer tick.Stop()
	defer timeout.Stop()
	for {
		for _, m := range env.hub.sent() {
			if m.SessionID == session && strings.Contains(m.Text, text) {
				return
			}
		}
		select {
		case <-tick.C:
		case <-timeout.C:
			t.Fatalf("%s never received %q; sent %+v, %d starts", session, text, env.hub.sent(), env.hub.startCount())
		}
	}
}
