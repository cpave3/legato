package main

import (
	"context"
	"log"
	"maps"
	"net"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/discovery"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/version"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// approvalRuntime is the approval service of one Legato process, with the
// watcher that turns native agents' requests into approvals.
type approvalRuntime struct {
	approvals *service.ApprovalService
	// caseReplies sends agents' replies to Argus; nil without it.
	caseReplies *service.CaseReplyService
	// brokerOwner says whether this process serves the broker now.
	brokerOwner func() bool
	devices     *service.DeviceService
	watcher     *service.ApprovalWatcher
	credentials *service.CredentialBroker
	// caseAttention keeps Argus's cases in Attention; set by the first
	// Attention service registered. Every Attention service shares the
	// database and the bus, so any of them serves the routes.
	caseAttention *service.CaseAttentionService
	stop          func()
	// channels are the credential channels this process built, nil
	// without a credential.
	channels *service.CredentialChannels
	// reviews runs review passes on this worker's handoffs, once wired
	// (wireTaskHandoffs); submit_review reaches it through the broker.
	reviews *service.ReviewPassService
	// scope is Legato Scope's pool of pins and origin subscriptions.
	scope *service.ScopeService
	// work is the state engine, which serves every work item's state.
	work *service.WorkEngine
	// missionViewed hears whether a page of the web server is on Mission
	// Control.
	missionViewed func(on bool)
	// contains says what this Legato's and its workers' commits contain.
	contains *service.CommitContainment
	// mcp is the operator's MCP connections and the broker that calls
	// them for agents; nil without a credential broker.
	mcp *mcpBrokerRuntime

	cfg  *config.Config
	mu   sync.Mutex
	port string
}

// startApprovals builds the approval service both runtimes share, with the
// credential broker that applies decisions on credential requests. agents
// may be nil (no tmux); then agent requests are not watched. The
// notification link uses SetServerURL's address, or web.public_url.
func startApprovals(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, agents service.AgentService) *approvalRuntime {
	rt := &approvalRuntime{cfg: cfg, stop: func() {}}
	rt.approvals = newApprovalService(cfg, db, bus, rt.url)
	// Devices that sign decisions; only this host process checks them.
	rt.devices = service.NewDeviceService(db, rt.approvals, service.DeviceServiceOptions{AndroidDigests: cfg.ApprovalDevices.AndroidAppDigestBytes()})
	stops := []func(){}
	var stopCredentials func()
	rt.credentials, stopCredentials = startCredentials(ctx, cfg, db, bus, rt.approvals, agents)
	stops = append(stops, stopCredentials)
	dropSecretEnv()
	if rt.credentials != nil {
		var reconcile func(context.Context) error
		if agents != nil {
			reconcile = agents.ReconcileSessions
		}
		host := startChannelHost(ctx, cfg, db, rt.credentials, bus, ipc.SocketDir(), reconcile)
		stops = append(stops, host.Stop)
		giveSessionsChannels(agents, host.Channels())
		rt.channels = host.Channels()
	}
	// Sandboxed agents' Docker sockets (agents.sandbox.docker).
	if docker := startDockerHost(ctx, cfg, db, bus); docker != nil {
		stops = append(stops, docker.Stop)
	}
	// Legato Scope: pins sent from live pages, pushed to subscribing agents.
	var stopScope func()
	rt.scope, stopScope = startScope(ctx, cfg, db, bus, agents)
	stops = append(stops, stopScope)
	// The broker agent-side processes ask instead of the store.
	rt.caseReplies = newCaseReplyService(cfg, db, bus, true)
	changeSets := startChangeSets(ctx, cfg, db, rt.approvals, agents, nil)
	processSpeech = newReeveVoice(cfg, db, rt.credentials, bus)
	var stopMCP func()
	rt.mcp, stopMCP = startMCPBroker(cfg, db, rt.credentials, rt.approvals)
	stops = append(stops, stopMCP)
	var scope cli.MCPScope
	if rt.scope != nil {
		scope = rt.scope
	}
	// Which work item each run, loop, pull request and agent belongs to, and
	// what state each work item is in: what the API serves, agents read and
	// declare over the broker, and the Reeve's work_items answers.
	work := newWorkRuntime(ctx, cfg, db, bus, broadcastWorkItems)
	deps := hostBrokerDeps(cfg, db, agents, rt.credentials, rt.caseReplies, rt.reviewPasses, rt.mcp.upstream(), scope, work.engine)
	broker := startBrokerHost(ctx, db, ipc.SocketDir(), brokerHostOptions{Deps: deps})
	stops = append(stops, broker.Stop)
	rt.brokerOwner = broker.Owner
	if rt.mcp != nil {
		go rt.mcp.sweep(ctx, broker.Owner, db)
	}
	work.start(bus, broker.Owner)
	rt.missionViewed = missionTeller(ctx, db, processMission, service.MissionPresenceEvery, broadcastWorkItems)
	rt.work, rt.contains = work.engine, work.contains
	stops = append(stops, work.stop)
	if agents != nil {
		go whileBrokerOwner(ctx, broker.Owner, 2*time.Second, func(ctx context.Context) {
			if err := agents.ReconcileSessions(ctx); err != nil {
				log.Printf("reconciling agent exits: %v", err)
			}
		})
	}
	// Approved change sets are run by the process that serves the broker.
	go whileBrokerOwner(ctx, broker.Owner, 2*time.Second, func(ctx context.Context) {
		changeSets.RunQueued(ctx)
		changeSets.ReportRestarts(ctx, processStart, version.String())
	})
	// And so is compaction past agents.compact.auto_percent.
	if autoCompactor := newAutoCompactor(db, agents); autoCompactor != nil {
		go whileBrokerOwner(ctx, broker.Owner, service.AutoCompactCheckEvery, func(ctx context.Context) { autoCompactor.Check(ctx) })
	}
	// So are the agents the Reeve watches: it is told what they did.
	if processWatcher != nil {
		go whileBrokerOwner(ctx, broker.Owner, service.ReeveWatchCheckEvery, func(ctx context.Context) { processWatcher.Check(ctx) })
	}
	if rt.caseReplies != nil {
		// Replies are sent by the process that serves the broker.
		repliesCtx, stopReplies := context.WithCancel(ctx)
		go whileBrokerOwner(repliesCtx, broker.Owner, 15*time.Second, rt.caseReplies.SendDue)
		stops = append(stops, stopReplies)
	}
	if agents != nil {
		giveSessionsBroker(agents, db, broker.SocketPath())
	}
	rt.stop = func() {
		for _, stop := range stops {
			stop()
		}
	}
	if agents == nil {
		return rt
	}
	rt.watcher = service.NewApprovalWatcher(rt.approvals, agents, service.ApprovalWatcherOptions{
		Sessions: db.ListAgentSessions,
		// Every native agent's tool calls, from the first event of its
		// stream, into agent_tool_calls (LEG-906).
		ToolCalls: service.NewToolCallCapture(db),
		TaskTitle: func(ctx context.Context, taskID string) string {
			if task, err := db.GetTask(ctx, taskID); err == nil {
				return task.Title
			}
			return ""
		},
	})
	// An edit a native agent makes in its working folder is evidence of
	// its stage (Implementing).
	rt.watcher.AddListener(workStagesFor(db, bus).ObserveNativeEvent)
	stops = append(stops, rt.watcher.Start(ctx, bus))
	// Plans, review tours, review passes and pull requests move stages
	// once each, as they happen.
	stops = append(stops, service.StartWorkStageMilestones(ctx, bus, workStagesFor(db, bus), db))
	if rt.channels != nil {
		// A push through the proxy is evidence of its agent's work, and in
		// review again when it lands on an open pull request.
		stages := workStagesFor(db, bus)
		rt.channels.AddPushListener(func(push service.GitPush) {
			go stages.Pushed(context.Background(), push)
		})
		// What was read of the pushed branches' pull requests is another
		// commit's: no surface reports it as theirs until they are read again.
		rt.channels.AddPushListener(func(push service.GitPush) {
			go service.InvalidatePRStatuses(context.Background(), db, bus, push)
		})
	}
	return rt
}

// SetServerURL records the port this process's web server listens on, for
// the link in approval notifications.
func (rt *approvalRuntime) SetServerURL(_ string, port string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.port = port
}

func (rt *approvalRuntime) url() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return approvalServerURL(rt.cfg, rt.port, discovery.ReachableIPv4)
}

// config is the configuration this process runs with; an empty one
// without a runtime.
func (rt *approvalRuntime) config() *config.Config {
	if rt == nil || rt.cfg == nil {
		return &config.Config{}
	}
	return rt.cfg
}

// serverURL gives this server's address for a phone, as the approval
// notifications' links use it; nil without a runtime.
func (rt *approvalRuntime) serverURL() func() string {
	if rt == nil || rt.cfg == nil {
		return nil
	}
	return rt.url
}

// approvalServerURL is the address a phone uses for this server, for the
// link in an approval notification: web.public_url, else the TLS host name,
// else the first local network address. port is the one the web server
// listens on, when known; else web.port.
func approvalServerURL(cfg *config.Config, port string, ips func() []string) string {
	if cfg.Web.PublicURL != "" {
		return cfg.Web.PublicURL
	}
	if port == "" {
		port = cfg.Web.Port
	}
	if port == "" {
		port = "3080"
	}
	scheme := "http"
	if tlsEnabled(cfg) {
		scheme = "https"
	}
	if tlsEnabled(cfg) && cfg.Web.TLS.Hostname != "" {
		return scheme + "://" + net.JoinHostPort(cfg.Web.TLS.Hostname, port)
	}
	if list := ips(); len(list) > 0 {
		return scheme + "://" + net.JoinHostPort(list[0], port)
	}
	return ""
}

// attach gives a web server the approvals API and the agents' events.
func (rt *approvalRuntime) attach(srv *server.Server) {
	srv.SetApprovalService(rt.approvals)
	srv.SetDeviceService(rt.devices)
	srv.StartApprovalEvents()
	if rt.credentials != nil {
		srv.SetCredentialBroker(rt.credentials)
	}
	if rt.watcher != nil {
		srv.UseAgentEvents(rt.watcher)
	}
	rt.mcp.attach(srv)
	if rt.scope != nil {
		srv.SetScopeService(rt.scope)
		srv.StartScopeEvents()
	}
	if rt.work != nil {
		srv.SetWorkItems(rt.work)
		srv.StartWorkItemEvents()
		srv.SetMissionViewers(rt.missionViewed)
	}
}

// registerApprovalAttention shows pending approvals in Attention.
func registerApprovalAttention(attention *service.AttentionService, rt *approvalRuntime) {
	if rt == nil || rt.approvals == nil {
		return
	}
	adapter := service.NewApprovalAttentionAdapter(rt.approvals)
	mustRegister(attention.RegisterProducerWithEvents(adapter, events.EventApprovalChanged))
	mustRegister(attention.RegisterHandler(adapter.Producer(), adapter))
	// A device reset at the host; `legato device reset` sends approval_changed.
	if rt.devices != nil {
		mustRegister(attention.RegisterProducerWithEvents(service.NewDeviceAttentionAdapter(rt.devices), events.EventApprovalChanged))
	}
	// What went wrong between Legato and Argus.
	if rt.cfg != nil && rt.cfg.Integrations.Argus != nil {
		mustRegister(attention.RegisterProducerWithEvents(service.NewIntegrationAttentionAdapter(rt.approvals.Store()), events.EventDelegationChanged))
	}
	// Argus's cases. Registered without Argus too, so that its items are
	// resolved when it is removed from the configuration.
	cases := newCaseAttentionService(rt.cfg, rt.approvals.Store(), attention)
	mustRegister(attention.RegisterProducerWithEvents(cases.Producer(), events.EventPRStatusUpdated, events.EventCardsRefreshed))
	if rt.caseAttention == nil {
		rt.caseAttention = cases
	}
}

// newCaseAttentionService takes Argus's cases into an Attention service;
// without integrations.argus it refuses them and shows none.
func newCaseAttentionService(cfg *config.Config, db *store.Store, attention *service.AttentionService) *service.CaseAttentionService {
	opts := service.CaseAttentionOptions{Attention: attention, Owners: service.NewOwnerLookupService(db, nil, "")}
	if cfg != nil && cfg.Integrations.Argus != nil {
		opts.Origin = cfg.Integrations.Argus.URL
	}
	return service.NewCaseAttentionService(db, opts)
}

// setReviewPasses keeps the review loop for submit_review.
func (rt *approvalRuntime) setReviewPasses(reviews *service.ReviewPassService) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.reviews = reviews
}

// reviewPasses is the review loop, nil until it is wired.
func (rt *approvalRuntime) reviewPasses() cli.MCPReviews {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.reviews == nil {
		return nil
	}
	return rt.reviews
}

// hostBrokerDeps is what the host's broker serves agent-side processes:
// Legato's MCP tools, forwarded commands of the sandbox, and, with a
// credential broker, the values `legato credential get` and `exec` ask for.
func hostBrokerDeps(cfg *config.Config, db *store.Store, agents service.AgentService, credentials *service.CredentialBroker, caseReplies *service.CaseReplyService, reviews func() cli.MCPReviews, upstream cli.MCPUpstream, scope cli.MCPScope, work *service.WorkEngine) cli.BrokerDeps {
	deps := cli.BrokerDeps{Push: agentPushNotifier(cfg), OS: agentOSNotifier(cfg), ClaudeModels: cfg.Adapters["claude-code"].Models}
	deps.ClaudeTmpDir = func(executionID string) string { return sandboxScratch(cfg).Tmp(executionID) }
	if typer, ok := agents.(service.OperatorTyper); ok && agents != nil {
		deps.TypeOperatorMessage = typer.TypeOperatorMessage
	}
	// The knowledge base is read from the live settings on every listing
	// and call, not from cfg, so one saved while Legato runs is offered.
	knowledge := knowledgeFor(cfg, db)
	rooms := knowledgeRoomsFor(cfg, db, nil, nil)
	// The plugins' tools, read from the plugins folder on every listing
	// and call.
	plugins := pluginServiceFor(cfg, db)
	deps.Ops = cli.MCPBrokerOps(func(cli.BrokerCaller) cli.MCPOptions {
		opts := cli.MCPOptions{Store: db, Version: version.String(), ResourceDomains: cfg.Agents.MCP.ResourceDomains,
			ImageDir: agentUIImageRoot(cfg), VideoDir: agentUIVideoRoot(cfg), Stacks: hostStackSupport(), Knowledge: knowledge, Rooms: rooms, Plugins: plugins}
		if peers, ok := agents.(cli.MCPPeers); ok && agents != nil {
			opts.Agents = peers
		}
		if credentials != nil {
			opts.Credentials = credentials
		}
		if caseReplies != nil {
			opts.CaseReplies = caseReplies
		}
		if reviews != nil {
			opts.Reviews = reviews()
		}
		opts.Reeve = reeveTools(cfg, db)
		// A pure trial's message_reeve reaches the stand-in (LEG-928).
		if delivery, ok := agents.(service.EvalReeveDelivery); ok && agents != nil {
			opts.EvalReeve = service.NewEvalReeve(db, delivery)
		}
		opts.Upstream = upstream
		opts.Scope, opts.Work = scope, work
		return opts
	})
	// Agents in the sandbox run their own `legato` commands here.
	deps.Ops["cli.run"] = cliRunOp(legatoBinary(), *sandboxScratch(cfg), func(ctx context.Context, taskID string) bool {
		return service.IsReeveTask(ctx, db, taskID)
	})
	// review-pass feedback and answer act for the caller's own session,
	// which only its broker token names (B4).
	maps.Copy(deps.Ops, cli.ReviewPassBrokerOps(db, agentHasSkill(cfg, db), work))
	// legato work acts for the caller's own agent, on its own card.
	maps.Copy(deps.Ops, cli.WorkBrokerOps(work))
	// Values come from this broker, whose stores (1Password) stay signed in.
	if credentials != nil {
		maps.Copy(deps.Ops, cli.CredentialBrokerOps(credentials))
	}
	return deps
}
