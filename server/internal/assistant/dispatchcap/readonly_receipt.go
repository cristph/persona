package dispatchcap

import (
	"cmp"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// ReadonlyStillApplies tells the caller of task_plan that a task naming full access beside readonly is read-only all the
// same: one note, or none when the task is writable or named no full access. It holds under both settings: on instructions
// alone a Claude Code task does run in the bypassPermissions it named, and is still told not to write.
func ReadonlyStillApplies(lang i18n.Lang, title string, readonly bool, capability, permission string) []string {
	var asked []string
	if strings.TrimSpace(capability) == "full" {
		asked = append(asked, "capability: full")
	}
	if strings.TrimSpace(permission) == proto.ModeBypass {
		asked = append(asked, "permission: "+proto.ModeBypass)
	}
	if !readonly || len(asked) == 0 {
		return nil
	}
	return []string{i18n.T(lang, "assistant-tasks.readonly_still_applies", i18n.Args{
		"task": strings.TrimSpace(title), "request": strings.Join(asked, ", "),
	})}
}

// EchoReadonly is EchoTask for a read-only launch. It names what holds the Agent back, sandbox blocks writes and prompt
// only asks, and the mode the Agent starts in. The stored mode is plan for every runtime, the value older nodes read
// (#34501), so it cannot be shown as is. A receipt can be written before the start settles that mode for fit; kept says
// that the start keeps permission instead, as a task dispatched again with continues does. engine says that the Agent
// opens in a runtime such as Paseo.
func EchoReadonly(resolved assistantwire.ResolvedLaunchWire, fit TaskLauncher, permission string, kept, engine bool) string {
	protection, mode := "sandbox", proto.ModePlan
	switch {
	case resolved.PromptOnlyReadonly():
		protection, mode = "prompt", permission
		if !kept {
			mode = TaskDefault(fit, true, permission, "", nil)
		}
	case !engine && resolved.Runtime != "codex":
		mode = proto.ModeDefault // what the node guards; Codex has a plan sandbox of its own, and an engine only plans
	}
	return " [capability=readonly, readonly_mode=" + protection + ", permission_mode=" + cmp.Or(mode, proto.ModePlan) + "]"
}
