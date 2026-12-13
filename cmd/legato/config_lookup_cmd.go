package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// configLookup opens what legato config search|get|set|reset|explain read:
// the configuration, the database and a settings service that knows the
// configuration reference.
func configLookup(command string, jsonMode bool) (*config.Config, *store.Store, *service.SettingsService, int, bool) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, nil, renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode), false
	}
	db, err := openStore(cfg)
	if err != nil {
		return nil, nil, nil, renderCommandError(command, &commandError{Code: "database", Message: err.Error(), Exit: exitEnvironment}, jsonMode), false
	}
	settings := service.NewSettingsService(db, nil)
	settings.SetReference(configReferencePage())
	return cfg, db, settings, 0, true
}

// runConfigSearchCmd is `legato config search <query>`.
func runConfigSearchCmd(args []string) int {
	const command = "config.search"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("config", "search"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) == 0 {
		return renderCommandError(command, usageError("missing_argument", "give words to search for"), jsonMode)
	}
	_, db, settings, code, ok := configLookup(command, jsonMode)
	if !ok {
		return code
	}
	defer db.Close()
	limit, _ := strconv.Atoi(parsed.Values["limit"])
	hits, err := settings.Search(context.Background(), strings.Join(parsed.Positionals, " "), limit)
	if err != nil {
		return renderCommandError(command, commandDomainError(err), jsonMode)
	}
	var text strings.Builder
	for _, h := range hits {
		writeHitLine(&text, h)
	}
	if len(hits) == 0 {
		text.WriteString("No setting matches.\n")
	}
	if hits == nil {
		hits = []service.SettingHit{}
	}
	return writeCommandSuccess(command, map[string]any{"hits": hits}, text.String(), jsonMode)
}

func writeHitLine(b *strings.Builder, h service.SettingHit) {
	fmt.Fprintf(b, "%s", h.Ref)
	if h.Value != nil {
		value, _ := json.Marshal(h.Value)
		fmt.Fprintf(b, " = %s", value)
	}
	fmt.Fprintf(b, "  (%s)\n", strings.Join(cli.SettingFacts(h), "; "))
	if h.Help != "" {
		fmt.Fprintf(b, "    %s\n", h.Help)
	}
}

// runConfigGetCmd is `legato config get <ref>`.
func runConfigGetCmd(args []string) int {
	const command = "config.get"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("config", "get"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 1 {
		return renderCommandError(command, usageError("missing_argument", "give one setting, list, list/name or list/name.field"), jsonMode)
	}
	_, db, settings, code, ok := configLookup(command, jsonMode)
	if !ok {
		return code
	}
	defer db.Close()
	d, err := settings.Describe(context.Background(), parsed.Positionals[0])
	if err != nil {
		return renderCommandError(command, commandDomainError(err), jsonMode)
	}
	var text strings.Builder
	writeHitLine(&text, d.SettingHit)
	if d.Default != nil {
		value, _ := json.Marshal(d.Default)
		fmt.Fprintf(&text, "    default: %s\n", value)
	}
	if d.Explain != "" {
		fmt.Fprintf(&text, "    combines with other settings: legato config explain %s\n", d.Explain)
	}
	for _, e := range d.Entries {
		writeHitLine(&text, e)
	}
	return writeCommandSuccess(command, d, text.String(), jsonMode)
}

// runConfigSetCmd is `legato config set <ref> <value>` and runConfigResetCmd
// `legato config reset <ref>`: the change checked, then put to the
// operator as a change set through the settings routes at the setting's
// own class (a config.yaml edit for what the file pins).
func runConfigSetCmd(args []string) int { return runConfigChange("config.set", "set", args) }

func runConfigResetCmd(args []string) int { return runConfigChange("config.reset", "reset", args) }

func runConfigChange(command, verb string, args []string) int {
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("config", verb))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	want := 1
	if verb == "set" {
		want = 2
	}
	if len(parsed.Positionals) != want {
		msg := "give the setting to reset, or list/name to delete"
		if verb == "set" {
			msg = "give the setting and its value: legato config set <ref> <json-value>"
		}
		return renderCommandError(command, usageError("missing_argument", msg), jsonMode)
	}
	ref := parsed.Positionals[0]
	_, db, settings, code, ok := configLookup(command, jsonMode)
	if !ok {
		return code
	}
	defer db.Close()
	ctx := context.Background()
	action, value := service.SettingActionReset, json.RawMessage(nil)
	if verb == "set" {
		action, value = service.SettingActionSet, cliValue(parsed.Positionals[1])
	}
	plan, err := settings.PlanChange(ctx, ref, value, action)
	if err != nil {
		return renderCommandError(command, commandDomainError(err), jsonMode)
	}
	reason := firstNonEmpty(parsed.Values["reason"], "legato config "+verb+" "+plan.Ref)
	changeSets := service.NewChangeSetService(service.ChangeSetOptions{
		Store: db, Approvals: service.NewApprovalService(db, service.ApprovalServiceOptions{}),
		Settings: settings, Classify: classifyCall,
	})
	out, err := changeSets.ProposeSettingChange(ctx, reason, plan)
	if err != nil {
		return renderCommandError(command, commandDomainError(err), jsonMode)
	}
	ipc.Broadcast(ipc.Message{Type: "approval_changed"})
	var text strings.Builder
	fmt.Fprintf(&text, "%s %s (class %s)", action, plan.Ref, plan.Class)
	if plan.ConfigEdit {
		fmt.Fprintf(&text, ": %s", plan.Why)
	}
	text.WriteString(".\n")
	if plan.Diff != "" {
		text.WriteString(plan.Diff)
	}
	fmt.Fprintf(&text, "Change set %s waits for your approval in the approval tray (approval %s, needs %s).\n", out.ID, out.ApprovalID, out.Level)
	return writeCommandSuccess(command, map[string]any{"plan": plan.Shown(), "change_set": out}, text.String(), jsonMode)
}

// cliValue reads a value typed on the command line as JSON, else as a
// string: true, 3 and {"agent":"codex"} are JSON, codex is "codex".
func cliValue(s string) json.RawMessage {
	if json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}
	raw, _ := json.Marshal(s)
	return raw
}

// runConfigExplainCmd is `legato config explain <key> [--repo] [--loop]`.
// It computes in this process with the settings as they are now; a running
// Legato uses the values it started with until it restarts, which its API
// (GET /api/config/explain) answers with.
func runConfigExplainCmd(args []string) int {
	const command = "config.explain"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("config", "explain"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 1 {
		return renderCommandError(command, usageError("missing_argument", "give the key to explain: "+strings.Join(service.ExplainableKeys, " or ")), jsonMode)
	}
	cfg, db, _, code, ok := configLookup(command, jsonMode)
	if !ok {
		return code
	}
	defer db.Close()
	x, err := settingsExplainer(cfg, db, true).Explain(context.Background(), parsed.Positionals[0], parsed.Values["repo"], parsed.Values["loop"])
	if err != nil {
		return renderCommandError(command, commandDomainError(err), jsonMode)
	}
	x.Notes = append(x.Notes, "Computed by this command with the settings as they are now; a running Legato keeps the values it started with until it restarts.")
	return writeCommandSuccess(command, x, cli.FormatExplanation(x), jsonMode)
}
