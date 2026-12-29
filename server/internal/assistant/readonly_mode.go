package assistant

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistant/task/permconfirm"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	readonlyModeKey = "assistant.readonly_mode"
	readonlySandbox = "sandbox"
	readonlyPrompt  = "prompt"
)

func validReadonlyMode(mode string) bool {
	return mode == readonlySandbox || mode == readonlyPrompt
}

func readonlyModeOf(v Settings) string {
	if v.ReadonlyMode == readonlyPrompt {
		return readonlyPrompt
	}
	return readonlySandbox
}

// ownerApproved reports whether the owner started t themselves or granted its launch, on a card that named its mode.
func (t *PlanTask) ownerApproved() bool {
	return t.OwnerStarted || t.PermissionConfirmation != nil || t.ExecutionDecisionID != ""
}

// startReadonlyMode is the readonly_mode t's own start follows. A plain task starts in the mode its card named, and so
// does the first stage of a pipeline that is read-only as a whole. No other read-only stage does (#46122).
func (t *PlanTask) startReadonlyMode(setting string) string {
	if !t.roleInitial {
		return setting
	}
	cardMode := ""
	if t.PermissionConfirmation != nil {
		cardMode = t.PermissionConfirmation.Effective
	}
	return permconfirm.ReadonlyMode(setting, t.ownerApproved(), cardMode)
}

// followupReadonlyMode is the readonly_mode for an Agent that goes on with t: a replacement, a resumed session or a
// later pipeline stage. A plan that cannot be read may have been approved.
func (s *Service) followupReadonlyMode(ctx context.Context, t Todo) string {
	setting := readonlyModeOf(s.settings(ctx))
	if setting == readonlySandbox {
		return setting
	}
	p, i, err := s.findPlanAssignment(ctx, t, nil)
	approved := err != nil || t.PlanID != ""
	if err == nil && p != nil {
		approved = p.Tasks[i].ownerApproved()
	}
	return permconfirm.ReadonlyMode(setting, approved, "")
}

func (s *Service) setReadonlyMode(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
	var mode string
	if err := json.Unmarshal(raw, &mode); err != nil || !validReadonlyMode(mode) {
		return nil, i18n.Err("assistant-profile.bad_readonly_mode")
	}
	before := readonlyModeOf(s.settings(ctx))
	if mode == before {
		return &ownChange{summary: readonlyModeKey + " is unchanged"}, nil
	}
	if s.store() == nil {
		return nil, fmt.Errorf("no database on this manager")
	}
	assign := func(v *Settings) error { v.ReadonlyMode = mode; return nil }
	return &ownChange{
		batchProfile: &reversibleSetting{assign: assign},
		cardText: func(l i18n.Lang) string {
			return i18n.T(l, "assistant-settings_tool.change_readonly_mode", i18n.Args{"before": before, "after": mode})
		},
		apply: func(ctx context.Context) (string, error) {
			if _, err := s.updateSettings(ctx, assign); err != nil {
				return "", err
			}
			s.settingsChanged(ctx)
			return readonlyModeKey + " is " + mode + " for task and pipeline stage starts, retries and follow-ups", nil
		},
	}, nil
}
