package main

import (
	"context"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/worktree"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// integrationDeps is what the integration routes need from a host runtime.
type integrationDeps struct {
	cfg       *config.Config
	db        *store.Store
	bus       *events.Bus
	agents    service.AgentService
	board     service.BoardService
	approvals *approvalRuntime
	// repos is the repository cache handed-off tasks are cloned from; nil
	// when there is none.
	repos *service.RepositoryService
	// workflows runs review loops on any pull request
	// (github.pr.review_passes); nil when there is none.
	workflows *service.WorkflowService
	// reviewPrompt is told the review-pass engine once it runs; nil for
	// none.
	reviewPrompt *service.ReviewPromptAttentionAdapter
	// prs is PR tracking, which a review loop asks to look again before it
	// refuses an agent author; nil when GitHub is not set up.
	prs service.PRTrackingService
	// engine is the process's review-pass engine (startReviewEngine),
	// which the host starts before its web server; nil for none.
	engine *reviewEngine
	// sync is the ticket sync, from which each review pass reads its
	// card's ticket now (service.TicketRefresher, LEG-1119); nil for none.
	sync service.SyncService
}

// wireIntegrations gives a web server what integrations (Argus) use on
// /api/integrations/: scoped tokens, owner lookup and, with
// integrations.argus configured, delegations and Argus's cases in
// Attention. It is called for both web
// servers. See docs/ai/integrations.md.
func wireIntegrations(srv *server.Server, deps integrationDeps) (stop func()) {
	srv.SetIntegrationAuth(service.NewIntegrationTokenService(deps.db))
	srv.SetOwnerLookup(service.NewOwnerLookupService(deps.db, deps.agents, deps.cfg.Web.PublicURL))
	var argus *service.ArgusSettings
	if a := deps.cfg.Integrations.Argus; a != nil {
		argus = &service.ArgusSettings{URL: a.URL, Delivery: a.Delivery, Agent: a.Agent}
	}
	overview := service.NewIntegrationOverview(deps.db, argus)
	// Burnlite is connected from Settings as well as from the CLI: the
	// browser comes back to this server's /oauth/callback.
	secretStore := configuredSecretStore(deps.cfg, deps.db)
	burnlite := service.NewBurnliteSettings(deps.db, service.NewIntegrationConnector(deps.db, service.SealedIntegrationSecrets{Store: secretStore}, nil),
		service.BurnliteSettingsOptions{ConfiguredURL: deps.cfg.Burnlite.URL, ConfiguredProjects: pinnedBurnliteProjects(deps.cfg), SecretSource: secretStore.Source,
			Connections: burnliteConnections(deps.cfg, deps.db)})
	overview.SetBurnlite(burnlite)
	srv.SetBurnliteSettings(burnlite)
	bots := chatBotsFor(deps.cfg, deps.db)
	overview.SetChatBots(bots)
	srv.SetChatBots(bots)
	srv.SetIntegrationOverview(overview)
	ctx, cancel := context.WithCancel(context.Background())
	// The review-pass engine runs in every host process with review passes
	// on (startReviewEngine); handoffs are one of its callers.
	wireReviewRuns(srv, deps.engine)
	stopHandoffs := wireTaskHandoffs(srv, deps)
	if deps.cfg.Integrations.Argus != nil && deps.approvals != nil && deps.approvals.caseAttention != nil {
		srv.SetCaseAttention(deps.approvals.caseAttention)
	}
	if delegations := newDelegationService(deps); delegations != nil {
		srv.SetDelegations(delegations)
		// A delegation a stopped Legato accepted and never delivered is
		// delivered by the one that serves the broker.
		if deps.approvals != nil && deps.approvals.brokerOwner != nil {
			go whileBrokerOwner(ctx, deps.approvals.brokerOwner, time.Minute, func(ctx context.Context) {
				delegations.ResumeStale(ctx, 5*time.Minute)
			})
		}
	}
	return func() {
		stopHandoffs()
		cancel()
	}
}

// newDelegationService is the Argus integration's delegation service, or nil
// when integrations.argus is not configured.
func newDelegationService(deps integrationDeps) *service.DelegationService {
	argus := deps.cfg.Integrations.Argus
	if argus == nil || deps.board == nil {
		return nil
	}
	agents, ok := deps.agents.(service.DelegationAgents)
	if !ok {
		return nil
	}
	opts := service.DelegationOptions{
		Delivery:     argus.Delivery,
		Agent:        argus.Agent,
		Repositories: delegationRepositories(deps.cfg, deps.db),
		Bus:          deps.bus,
	}
	if deps.cfg.Worktrees.Yggdrasil.Enabled {
		opts.Worktrees = service.NewWorktreeWorkflow(deps.db, worktree.NewRunner("yg"), checkoutInspector())
	}
	if deps.approvals != nil {
		opts.Approvals = deps.approvals.approvals
	}
	svc := service.NewDelegationService(deps.db, agents, deps.board, opts)
	svc.RegisterResolver()
	return svc
}

// delegationRepositories is the repository catalog, with each repository's
// first workspace resolved to its ID.
func delegationRepositories(cfg *config.Config, db *store.Store) []service.DelegationRepository {
	workspaces, _ := db.ListWorkspaces(context.Background())
	var repos []service.DelegationRepository
	for _, r := range cfg.Repositories {
		if r.Repo == "" || r.PrimaryDir == "" {
			continue
		}
		repo := service.DelegationRepository{Repo: r.Repo, PrimaryDir: r.PrimaryDir, BaseBranch: r.BaseBranch}
		if len(r.Workspaces) > 0 {
			for _, w := range workspaces {
				if strings.EqualFold(w.Name, r.Workspaces[0]) {
					id := w.ID
					repo.WorkspaceID = &id
					break
				}
			}
		}
		repos = append(repos, repo)
	}
	return repos
}

// newCaseReplyService is the service that sends agents' replies to Argus,
// or nil without integrations.argus. sending is false in a process that only
// records replies for the host to send (legato mcp serve without a broker).
func newCaseReplyService(cfg *config.Config, db *store.Store, bus *events.Bus, sending bool) *service.CaseReplyService {
	argus := cfg.Integrations.Argus
	if argus == nil {
		return nil
	}
	return service.NewCaseReplyService(db, service.CaseReplyOptions{
		Integration: "argus",
		URL:         argus.URL,
		Secrets:     service.SealedIntegrationSecrets{Store: configuredSecretStore(cfg, db)},
		Bus:         bus,
		NoSending:   !sending,
	})
}

// whileBrokerOwner runs work every interval while this process serves the
// broker, so exactly one Legato sends replies and finishes delegations.
func whileBrokerOwner(ctx context.Context, owner func() bool, every time.Duration, work func(context.Context)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if owner() {
				runBrokerSweep(ctx, work)
			}
		}
	}
}

// A sweep is one independent attempt. Recover here so its defers run and
// the next scheduled attempt still happens, without a tight retry loop.
func runBrokerSweep(ctx context.Context, work func(context.Context)) {
	defer func() {
		if cause := recover(); cause != nil {
			log.Printf("broker sweep panic: %v\n%s", cause, debug.Stack())
		}
	}()
	work(ctx)
}
