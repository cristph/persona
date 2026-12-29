package permconfirm

import "github.com/nwverse/persona/server/internal/proto"

// ReadonlyMode is the assistant.readonly_mode a read-only Agent follows: setting, unless the owner approved the work.
// On instructions alone Claude Code runs in full access, and Codex in its default mode, so the setting would take the
// Agent past what the owner's card named. Approved work is enforced instead, except for a start in cardMode plan.
func ReadonlyMode(setting string, approved bool, cardMode string) string {
	if approved && cardMode != proto.ModePlan {
		return "sandbox"
	}
	return setting
}
