package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"time"

	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/service"
)

// AgentUsageOp is the broker operation that records model requests.
const AgentUsageOp = "agent.usage"

type chimeraUsageHost interface {
	BridgeHost
	recordUsage(context.Context, []service.ChimeraUsage) error
}

// chimeraUsageWait is how long a record waits for a host that does not
// answer, and how often it asks: usage is dropped before it piles up.
var (
	chimeraUsageWait  = 2 * time.Minute
	chimeraUsageRetry = time.Second
)

// RunChimeraUsage records the model requests a Chimera mod writes as NDJSON,
// until its input ends. A record the host refuses is dropped.
func RunChimeraUsage(ctx context.Context, host BridgeHost, taskID, executionID string, stdin io.Reader) error {
	h, ok := host.(chimeraUsageHost)
	if !ok {
		return errors.New("host cannot record usage")
	}
	if _, err := h.Session(ctx, taskID, executionID); err != nil {
		return err
	}
	lines := bufio.NewScanner(stdin)
	lines.Buffer(make([]byte, 4096), 64<<10)
	for lines.Scan() {
		var report service.ChimeraUsage
		if json.Unmarshal(lines.Bytes(), &report) != nil {
			continue
		}
		if err := sendChimeraUsage(ctx, h, report); err != nil {
			return err
		}
	}
	return lines.Err()
}

// sendChimeraUsage records one request, waiting a while for a host that does
// not answer; one that is refused, or waited for too long, is dropped. Only
// the link's own end is an error.
func sendChimeraUsage(ctx context.Context, h chimeraUsageHost, report service.ChimeraUsage) error {
	deadline := time.Now().Add(chimeraUsageWait)
	for {
		err := h.recordUsage(ctx, []service.ChimeraUsage{report})
		if err == nil {
			return nil
		}
		if !errors.Is(err, broker.ErrUnreachable) || time.Now().After(deadline) {
			log.Printf("Chimera usage: dropped a request: %v", err)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(chimeraUsageRetry):
		}
	}
}

func (h *storeBridgeHost) recordUsage(ctx context.Context, reports []service.ChimeraUsage) error {
	return service.RecordChimeraUsage(ctx, h.s, h.session.ExecutionID, reports, time.Now().UTC())
}

func (h *brokerBridgeHost) recordUsage(ctx context.Context, reports []service.ChimeraUsage) error {
	return h.call(ctx, AgentUsageOp, map[string]any{"requests": reports}, nil)
}
