package dispatchcap

import (
	"cmp"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// DroppedFullAccess tells the caller of task_plan that readonly won over the full access the same task named: one note,
// or none when the task is writable or named no full access. readonly wins on purpose, only the silence was wrong.
func DroppedFullAccess(lang i18n.Lang, title string, readonly bool, capability, permission string) []string {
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
	return []string{i18n.T(lang, "assistant-tasks.readonly_over_full", i18n.Args{
		"task": strings.TrimSpace(title), "request": strings.Join(asked, ", "),
	})}
}

// echoReadonly names what holds a read-only task back beside the mode its Agent runs in: sandbox blocks writes, prompt
// only asks. The stored mode is plan either way, the value older nodes read (#34501), so it cannot be shown as is.
func echoReadonly(resolved assistantwire.ResolvedLaunchWire, permission, stored string) string {
	protection, mode, claude := "sandbox", stored, resolved.Runtime == "claude"
	if claude {
		mode = "default" // the node starts every enforced Claude Code in default mode behind its read-only hook
	}
	if resolved.PromptOnlyReadonly() {
		protection, mode = "prompt", cmp.Or(permission, stored)
		if claude {
			mode = proto.ModeBypass // as TaskDefault settles it; the receipt can be written before that
		}
	}
	label := " [capability=readonly, readonly_mode=" + protection
	if mode != "" {
		label += ", permission_mode=" + mode
	}
	return label + "]"
}
