package modelpool

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/proto"
)

// errReadonlyRestart is why a queued permission restart of a read-only dispatch is dropped, in the node's log.
var errReadonlyRestart = errors.New("the session was dispatched read-only; write access needs a continuation of its task with readonly: false")

// ReadonlyModesRefused refuses a permission change of a session that was dispatched read-only, before anything changes.
// Its dispatch_readonly lets the hub word it in the reader's language, so no other refusal may carry it (#46122).
func ReadonlyModesRefused(ctx context.Context, p interface {
	RefuseI18n(ctx context.Context, code, key string, data json.RawMessage) error
}) error {
	return p.RefuseI18n(ctx, proto.CodeModesUnsupported, "rpc-errors.session_modes_readonly",
		rawJSON(refusalData{Delivered: "none", Reason: "session_modes_unavailable", DispatchReadonly: true}))
}

// RestartRefusal is why a queued permission restart must not run: guestErr for a guest conversation, otherwise the
// session's read-only dispatch.
func RestartRefusal(guest bool, guestErr error) error {
	if guest {
		return guestErr
	}
	return errReadonlyRestart
}
