package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/version"
	"github.com/cpave3/legato/internal/service"
)

// runMCPServeContract is `legato mcp serve`: Legato's tools for the agent of
// one session, as a stdio MCP server. An agent tool starts it as a child and
// speaks the protocol over its stdin and stdout, so stdout carries protocol
// messages only and every diagnostic goes to stderr.
func runMCPServeContract(args []string) int {
	return runMCPServe(args, os.Stdin, os.Stdout)
}

func runMCPServe(args []string, in io.ReadCloser, out io.WriteCloser) int {
	const command = "mcp.serve"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("mcp", "serve"))
	if parseErr != nil {
		return renderCommandError(command, parseErr, false)
	}
	if len(parsed.Positionals) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "mcp serve accepts no positional arguments"), false)
	}
	// The session is the one whose pane this process was started in: Legato
	// puts both IDs in the pane's environment, and the agent tool hands that
	// environment (or these flags) to the servers it starts.
	taskID := strings.TrimSpace(parsed.Values["task"])
	if taskID == "" {
		taskID = strings.TrimSpace(os.Getenv("LEGATO_TASK_ID"))
	}
	executionID := strings.TrimSpace(parsed.Values["execution-id"])
	if executionID == "" {
		executionID = strings.TrimSpace(os.Getenv("LEGATO_EXECUTION_ID"))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	// A session with a broker gets the host's tools relayed through it, and
	// reads neither configuration nor store.
	if socket, token, ok := brokerSession(); ok && taskID != "" {
		relay, err := cli.MCPRelay(fallbackCtx(ctx), socket, token, version.String())
		switch {
		case err == nil:
			return serveMCP(ctx, relay, in, out)
		case !errors.Is(err, broker.ErrUnreachable) || sandboxed():
			// Nothing else can be reached: offer no tools, and say why.
			fmt.Fprintf(os.Stderr, "legato mcp serve: %v\n", err)
			return serveMCP(ctx, mcpserver.Options{Name: "legato", Title: "Legato", Version: version.String(),
				Instructions: "Legato's tools are unavailable in this session: " + err.Error()}, in, out)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, false)
	}
	db, err := openStore(cfg)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "database_unavailable", Message: err.Error(), Exit: exitEnvironment}, false)
	}
	defer db.Close()

	opts := cli.MCPOptions{
		Store: db, TaskID: taskID, ExecutionID: executionID,
		Version: version.String(), ResourceDomains: cfg.Agents.MCP.ResourceDomains,
		ImageDir: agentUIImageRoot(cfg), VideoDir: agentUIVideoRoot(cfg),
		Stacks: cli.StackSupport(ctx),
	}
	// The knowledge base's tools, while one is configured when this server
	// starts: an agent started before it was set needs a restart.
	opts.Knowledge = knowledgeFor(cfg, db)
	opts.Rooms = knowledgeRoomsFor(cfg, db, nil, nil)
	// The tools of the plugins that are on (LEG-1042).
	opts.Plugins = pluginServiceFor(cfg, db)
	// What the agent's card waits for; the process that computes is told.
	opts.Work = newWorkConditions(cfg, db, nil, workConditionsTeller(ctx, db, broadcastWorkItems))
	// request_access asks the credential broker, which records approvals
	// that a host Legato decides.
	if len(cfg.Credentials) > 0 || len(cfg.CredentialSources) > 0 {
		broker, err := configuredCredentialBroker(cfg, db, newApprovalService(cfg, db, nil, nil), nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "legato mcp serve: request_access is unavailable: %v\n", err)
		} else {
			opts.Credentials = broker
		}
	}
	// reply_case records the reply; the host Legato sends it to Argus.
	if replies := newCaseReplyService(cfg, db, nil, false); replies != nil {
		opts.CaseReplies = replies
	}
	// The peer tools reach other agents through tmux. Without it the rest of
	// the tools still work, so its absence costs those three and no more.
	if manager, tmuxErr := newAgentContractTmux(); tmuxErr == nil {
		workDir, _ := os.Getwd()
		agents := service.NewAgentService(db, manager, workDir, service.AgentServiceOptions{DisablePeerAwareness: true, PeerMessageSent: peerMessageSent})
		opts.Agents = agents
		// A pure trial's message_reeve reaches the stand-in (LEG-928).
		if delivery, ok := agents.(service.EvalReeveDelivery); ok {
			opts.EvalReeve = service.NewEvalReeve(db, delivery)
		}
		// The page_pin tools act on the pool here; a takeover notice reaches
		// the other agent through the same agent service.
		messenger, _ := agents.(service.ScopeMessenger)
		opts.Scope = standaloneScope(cfg, db, messenger)
	} else {
		fmt.Fprintf(os.Stderr, "legato mcp serve: peer tools are unavailable: %v\n", tmuxErr)
		opts.Scope = standaloneScope(cfg, db, nil)
	}

	return serveMCP(ctx, cli.MCPServerOptions(opts), in, out)
}

// serveMCP serves opts until the client goes away. A client that goes away
// closes stdin, which ends Serve without an error worth reporting; ctx ends
// it when the process is told to stop.
func serveMCP(ctx context.Context, opts mcpserver.Options, in io.ReadCloser, out io.WriteCloser) int {
	if err := mcpserver.Serve(ctx, opts, in, out); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "legato mcp serve: %v\n", err)
	}
	return exitOK
}
