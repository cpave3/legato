package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/cpave3/legato/config"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// RouteClass is what a call to a route needs when an agent makes it (the
// Reeve): read is free, change needs an approval, risky can need a signed
// one, never is refused whatever the approval. See docs/ai/reeve.md.
type RouteClass string

const (
	ClassRead   RouteClass = "read"
	ClassChange RouteClass = "change"
	ClassRisky  RouteClass = "risky"
	ClassNever  RouteClass = "never"
)

// routeClassEntry classes one method of one route, with a plain description
// for approval cards.
type routeClassEntry struct {
	Method      string
	Pattern     string
	Class       RouteClass
	Description string
}

// RouteInfo is the class of a request and what it does.
type RouteInfo struct {
	Method      string     `json:"method"`
	Pattern     string     `json:"pattern"`
	Class       RouteClass `json:"class"`
	Description string     `json:"description"`
	// Known is false for a route the table does not class: it counts as
	// risky.
	Known bool `json:"known"`
}

// reeveOwnCalls are the changes the Reeve makes with its own token, without
// an approval, each recorded as its own: the service says which it may make
// (one nudge for each stall, and what the engine lets it declare and clear).
var reeveOwnCalls = map[string]bool{
	"POST /api/work-items/{task_id}/nudge":             true,
	"POST /api/work-items/{task_id}/conditions":        true,
	"DELETE /api/work-items/{task_id}/conditions":      true,
	"DELETE /api/work-items/{task_id}/conditions/{id}": true,
}

// ReeveOwn says the call is one the Reeve makes itself. It is never part of a
// change set, which would run it as the operator.
func (i RouteInfo) ReeveOwn() bool { return i.Known && reeveOwnCalls[i.Method+" "+i.Pattern] }

var (
	classMuxOnce sync.Once
	classMux     *http.ServeMux
	classByKey   map[string]routeClassEntry
)

// buildClassMux registers every entry as "METHOD pattern" on a ServeMux of
// its own, so a request is matched to its entry the way the server's mux
// matches it to its handler.
func buildClassMux() {
	classMux = http.NewServeMux()
	classByKey = map[string]routeClassEntry{}
	noop := func(http.ResponseWriter, *http.Request) {}
	for _, e := range routeClassTable {
		key := e.Method + " " + e.Pattern
		if _, dup := classByKey[key]; dup {
			continue
		}
		classByKey[key] = e
		classMux.HandleFunc(key, noop)
	}
}

// ClassifyRequest is the class of a request: its route's entry in the
// table, the settings registry's class for a setting or a list, and risky
// for a route the table does not class.
func ClassifyRequest(r *http.Request) RouteInfo {
	classMuxOnce.Do(buildClassMux)
	_, pattern := classMux.Handler(r)
	e, ok := classByKey[pattern]
	// The web UI's catch-all serves pages, never an API call.
	if ok && e.Pattern == "/" && strings.HasPrefix(r.URL.Path, "/api/") {
		ok = false
	}
	// The API's catch-all answers 404: a GET there reads nothing, unless
	// the path is a route served for other methods, whose handler would
	// decide what a GET does.
	if ok && e.Pattern == notServedPattern {
		ok = false
	}
	if !ok || pattern == "" {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !servedForAnotherMethod(r) {
			return RouteInfo{Method: r.Method, Pattern: r.URL.Path, Class: ClassRead, Description: "Read a route Legato does not serve (it answers 404)", Known: false}
		}
		return RouteInfo{Method: r.Method, Pattern: r.URL.Path, Class: ClassRisky, Description: "A call Legato has no class for", Known: false}
	}
	info := RouteInfo{Method: e.Method, Pattern: e.Pattern, Class: e.Class, Description: e.Description, Known: true}
	if e.Method != http.MethodGet {
		switch e.Pattern {
		case "/api/config/settings/{key}":
			if s, found := config.LookupSetting(r.PathValue("key")); found {
				info.Class = RouteClass(s.Class)
				info.Description = settingVerb(r.Method) + " the setting " + s.Key + " (" + s.Title + ")"
			} else if v := pathTail(r.URL.Path, "/api/config/settings/"); v != "" {
				if s, found := config.LookupSetting(v); found {
					info.Class = RouteClass(s.Class)
					info.Description = settingVerb(r.Method) + " the setting " + s.Key + " (" + s.Title + ")"
				}
			}
		case "/api/attention/{id}/actions/{action_id}":
			if action := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]; stopsAWorkflowRun(action) {
				info.Class = ClassRisky
				info.Description = "Stop a workflow run from its attention item"
			}
		case "/api/config/lists/{list}/{name}":
			parts := strings.SplitN(pathTail(r.URL.Path, "/api/config/lists/"), "/", 2)
			if l, found := config.LookupEntryList(parts[0]); found {
				info.Class = RouteClass(l.Class)
				info.Description = settingVerb(r.Method) + " an entry of " + l.Title
			}
		}
	}
	return info
}

// notServedPattern is the API's catch-all, which answers 404 for a route
// Legato does not serve (notServedHandler).
const notServedPattern = "/api/"

// servedForAnotherMethod reports whether the table classes r's path for a
// method other than GET.
func servedForAnotherMethod(r *http.Request) bool {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		probe := r.Clone(r.Context())
		probe.Method = method
		if _, pattern := classMux.Handler(probe); pattern != "" {
			return true
		}
	}
	return false
}

func settingVerb(method string) string {
	if method == http.MethodDelete {
		return "Reset"
	}
	return "Change"
}

func pathTail(path, prefix string) string {
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	return strings.TrimPrefix(path, prefix)
}

// RouteClasses lists the table, for the Reeve's view of the API.
func RouteClasses() []RouteInfo {
	out := make([]RouteInfo, 0, len(routeClassTable))
	for _, e := range routeClassTable {
		out = append(out, RouteInfo{Method: e.Method, Pattern: e.Pattern, Class: e.Class, Description: e.Description, Known: true})
	}
	return out
}

// stopsAWorkflowRun reports whether a workflow step's action (or its
// Attention item's) ends the run as Cancel does: Stop on a step paused
// after a failure, or a gate's Stop.
func stopsAWorkflowRun(action string) bool {
	option, chose := strings.CutPrefix(action, service.GateChoiceAction(""))
	return action == service.PausedStop || (chose && strings.EqualFold(option, workflowengine.GateStop))
}

// ClassifyCall is ClassifyRequest for a call whose body is known (a change
// set's): a body can make a call riskier than its route, never less risky.
// Starting an agent whose containers may use the host network is risky,
// though starting an agent is a change.
func ClassifyCall(r *http.Request, body []byte) RouteInfo {
	info := ClassifyRequest(r)
	if !info.Known || r.Method != http.MethodPost {
		return info
	}
	switch info.Pattern {
	case "/api/agents/spawn", "/api/tasks/{id}/agent", "/api/agents/{task_id}/restart":
		var fields struct {
			DockerHostNetwork *bool `json:"docker_host_network"`
		}
		if json.Unmarshal(body, &fields) != nil || fields.DockerHostNetwork == nil {
			return info
		}
		if info.Pattern == "/api/agents/{task_id}/restart" {
			if *fields.DockerHostNetwork {
				info.Description += ", allowing its containers the host network"
			} else {
				info.Description += ", taking the host network away from its containers"
			}
		} else if *fields.DockerHostNetwork {
			info.Description += " whose containers may use the host network"
		} else {
			return info
		}
		info.Class = ClassRisky
	case "/api/workflow-runs/{run_id}/steps/{step_id}/action":
		var fields struct {
			Action string `json:"action"`
		}
		if json.Unmarshal(body, &fields) == nil && stopsAWorkflowRun(fields.Action) {
			info.Class = ClassRisky
			info.Description = "Stop a workflow run at a step"
		}
	}
	return info
}
