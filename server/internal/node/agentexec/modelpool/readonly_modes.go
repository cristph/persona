package modelpool

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// errReadonlyRestart is why a queued permission restart of a read-only dispatch is dropped, in the node's log.
var errReadonlyRestart = errors.New("the session was dispatched read-only; write access needs a continuation of its task with readonly: false")

// UpdateModes applies a pick of mode and effort to session id. A refused permission change of a read-only dispatch says
// so: in its text, and in dispatch_readonly, by which the hub words it in the reader's language.
func UpdateModes(ctx context.Context, id, mode, effort string, pending, changed *bool, appliedKind *string, queued any, p UpdatePorts) error {
	err := updateModes(ctx, id, mode, effort, pending, changed, appliedKind, queued, p)
	refused, ok := errors.AsType[*rpc.Error](err)
	if ok && refused.Code == proto.CodeModesUnsupported && mode != "" && p.IsDispatchReadonly(id) {
		var data refusalData
		_ = json.Unmarshal(refused.Data, &data)
		data.Reason, data.DispatchReadonly = "session_modes_unavailable", true
		return p.RefuseI18n(ctx, refused.Code, "rpc-errors.session_modes_readonly", rawJSON(data))
	}
	return err
}

// RestartRefusal is why a queued permission restart must not run: guestErr for a guest conversation, otherwise the
// session's read-only dispatch.
func RestartRefusal(guest bool, guestErr error) error {
	if guest {
		return guestErr
	}
	return errReadonlyRestart
}
