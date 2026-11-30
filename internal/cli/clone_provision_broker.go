package cli

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// CloneProvisionOp is `legato clone provision` for the caller's session.
const CloneProvisionOp = "clone.provision"

// BrokerCloneProvision gives the clone the caller's agent works in the
// operator's local files again, when that is on for its repository. The
// clone is found from the session the token names, never from what the
// agent says. The answer names files; what they hold never crosses the
// broker.
func BrokerCloneProvision(p *service.CloneProvisioner) BrokerOp {
	return func(ctx context.Context, caller BrokerCaller, _ json.RawMessage) (any, error) {
		clone, err := p.CloneOfAgent(ctx, caller.ExecutionID, caller.TaskID)
		if err == nil {
			var view service.CloneProvisionView
			if view, err = p.Again(ctx, clone.ID, false); err == nil {
				return view, nil
			}
		}
		switch {
		case errors.Is(err, store.ErrNotFound):
			return nil, refuse("not_found", "this session does not work in a clone Legato made for its task")
		case errors.Is(err, service.ErrProvisionOff), errors.Is(err, service.ErrProvisionReadOnly):
			return nil, refuse("forbidden", err.Error())
		}
		return nil, err
	}
}
