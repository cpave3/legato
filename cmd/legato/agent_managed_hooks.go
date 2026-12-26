package main

import (
	"context"
	"os"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
)

// managedHooksReportLimit is how long the runner gives its report to the
// broker. It never waits for a broker that is not listening.
const managedHooksReportLimit = time.Second

// runAgentManagedHooksRunContract is `legato agent managed-hooks run`, the
// managed-hooks runner the legato-hooks plugin's entries call (LEG-698;
// docs/ai/managed-hooks.md § The runner). It exits 0 whatever happens: a
// failure of the runner lets the agent go on.
func runAgentManagedHooksRunContract(args []string) int {
	parsed, err := parseCommandArgs(args, commandFlagSpecs("agent", "managed-hooks", "run"))
	if err != nil {
		os.Stderr.WriteString("legato managed hooks: " + err.Error() + "; passing\n")
		return 0
	}
	opts := cli.ManagedHooksRunOptions{
		Tool: parsed.Values["tool"], Event: parsed.Values["event"], Bundle: parsed.Values["bundle"],
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
	}
	if socket, token, ok := brokerSession(); ok {
		if opts.Tool == "codex" {
			opts.HoldStop = cli.BrokerBridgeHost(socket, token).HoldStop
		}
		opts.Report = func(report cli.ManagedHooksReport) error {
			ctx, cancel := context.WithTimeout(broker.WithoutWaiting(context.Background()), managedHooksReportLimit)
			defer cancel()
			return broker.Call(ctx, socket, token, cli.ManagedHooksOp, report, nil)
		}
	}
	return cli.RunManagedHooks(opts)
}
