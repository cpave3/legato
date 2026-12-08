package service

import (
	"context"
	"fmt"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

// knowledgeObMaxAge is how long the health route reuses what it found of ob.
const knowledgeObMaxAge = time.Minute

// ObReport is what Settings › Knowledge needs of ob to offer installing it:
// whether it is on Legato's PATH (and where, links followed), the version
// npm lists, the tested version, and whether npm and a new enough Node are
// there to install it.
type ObReport struct {
	Found    bool
	Path     string
	Version  string
	Tested   string
	NpmFound bool
	NodeOK   bool
}

// Report finds ob, npm and node now.
func (o *ObsidianHeadless) Report(ctx context.Context) ObReport {
	r := ObReport{Tested: ObsidianHeadlessTested}
	f := o.facts(ctx)
	r.Found, r.Path, r.NpmFound = f.ob != "", f.ob, f.npm != ""
	if f.listed && f.npmOb == f.ob {
		r.Version = f.version
	}
	if r.NpmFound {
		_, r.NodeOK = o.nodeVersion(ctx, f.npm)
	}
	return r
}

// ObInstallResult is an install of ob that ran: whether ob is now on
// Legato's PATH, and when it is not, the folder npm put it in.
type ObInstallResult struct {
	OnPath  bool
	Version string
	BinDir  string
	Message string
}

// Install installs the tested ob with npm, then finds it again:
// *ObPrereqError without npm or with a Node older than 22, *ObNpmError when
// npm fails.
func (o *ObsidianHeadless) Install(ctx context.Context) (ObInstallResult, error) {
	if err := o.installTested(ctx); err != nil {
		return ObInstallResult{}, err
	}
	if r := o.Report(ctx); r.Found {
		return ObInstallResult{OnPath: true, Version: r.Version}, nil
	}
	bin := o.npmBinDir(ctx)
	return ObInstallResult{
		BinDir:  bin,
		Message: fmt.Sprintf("installed, but %s is not on Legato's PATH: add it and restart Legato", bin),
	}, nil
}

// ObInstallRefusedError is an install of ob refused as things stand: the
// switch is off, or ob is already there.
type ObInstallRefusedError struct{ Reason string }

func (e *ObInstallRefusedError) Error() string { return e.Reason }

// obReport is ob as the health route reports it: nil while Legato does not
// run Obsidian Sync, else what was found within the last minute.
func (s *KnowledgeService) obReport(ctx context.Context, runSync bool) *ObReport {
	if !runSync {
		return nil
	}
	s.obMu.Lock()
	defer s.obMu.Unlock()
	if s.obAt.IsZero() || s.opts.Now().Sub(s.obAt) >= knowledgeObMaxAge {
		s.obCached, s.obAt = s.opts.Ob.Report(ctx), s.opts.Now()
	}
	r := s.obCached
	return &r
}

// ForgetOb has the next health report look for ob again.
func (s *KnowledgeService) ForgetOb() {
	s.obMu.Lock()
	s.obAt = time.Time{}
	s.obMu.Unlock()
}

// ForgetObOnToolChanges forgets what was found of ob whenever the bus says
// a tool changed (EventToolsChanged: an update applied here, or legato
// tools in another process), until ctx ends.
func (s *KnowledgeService) ForgetObOnToolChanges(ctx context.Context, bus *events.Bus) {
	changed, stop := bus.SubscribeInvalidations(events.EventToolsChanged)
	go func() {
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-changed:
				s.ForgetOb()
			}
		}
	}()
}

// InstallOb installs the tested ob for Obsidian Sync on the operator's word
// (Settings › Knowledge): *ObInstallRefusedError while Legato does not run
// Obsidian Sync or ob is already on its PATH, else what Install returns. It
// runs npm at once and waits for it.
func (s *KnowledgeService) InstallOb(ctx context.Context) (ObInstallResult, error) {
	cfg, err := s.settings.Effective(ctx)
	if err != nil {
		return ObInstallResult{}, fmt.Errorf("read the settings: %w", err)
	}
	if !cfg.Knowledge.Obsidian.RunSync {
		return ObInstallResult{}, &ObInstallRefusedError{Reason: "turn on Legato runs Obsidian Sync first"}
	}
	if path, err := s.opts.Ob.lookPath("ob"); err == nil {
		return ObInstallResult{}, &ObInstallRefusedError{Reason: "ob is already installed at " + resolved(path)}
	}
	defer s.ForgetOb()
	return s.opts.Ob.Install(ctx)
}
