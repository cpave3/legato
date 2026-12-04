package service

import (
	"sort"

	"github.com/cpave3/legato/internal/engine/workflow"
)

// How a workflow fits a page (LEG-795).
const (
	// PageFitReady takes a value from the page, and the page fills every
	// required input that has no default.
	PageFitReady = "ready"
	// PageFitNeeds takes a value from the page and still asks for some.
	PageFitNeeds = "needs"
	// PageFitOther takes nothing from the page.
	PageFitOther = "other"
)

// PageFill is an input a page value fills.
type PageFill struct {
	Input string `json:"input"`
	Value string `json:"value"`
	// Pending is a task not on the board yet: starting imports it.
	Pending bool `json:"pending,omitempty"`
}

// PageWorkflow is a workflow as a page offers it.
type PageWorkflow struct {
	Name        string     `json:"name"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Fit         string     `json:"fit"`
	Fills       []PageFill `json:"fills"`
	// Asks are the required inputs with no default the page does not fill.
	Asks     []string                  `json:"asks"`
	Inputs   map[string]workflow.Input `json:"inputs"`
	Favorite bool                      `json:"favorite,omitempty"`
}

// FitWorkflow is how a workflow fits a page of a kind with these values. A
// value fills an input of its name whose type takes it; task and repository
// inputs are filled by type, whatever their names. A workflow whose page
// block names other kinds takes nothing from the page; one whose page block
// is off is not offered (false).
func FitWorkflow(definition *workflow.Definition, kind string, values []PageValue) (PageWorkflow, bool) {
	if definition.Page != nil && definition.Page.Off {
		return PageWorkflow{}, false
	}
	out := PageWorkflow{
		Name: definition.Name, Title: definition.Title, Description: definition.Description,
		Fills: []PageFill{}, Asks: []string{}, Inputs: definition.Inputs,
	}
	if out.Inputs == nil {
		out.Inputs = map[string]workflow.Input{}
	}
	offered := definition.OfferedOn(kind)
	names := make([]string, 0, len(definition.Inputs))
	for name := range definition.Inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		input := definition.Inputs[name]
		if value, ok := pageValueFor(name, input.Type, values); ok && offered {
			out.Fills = append(out.Fills, PageFill{Input: name, Value: value.Value, Pending: value.Pending})
			continue
		}
		if input.Required && input.Default == nil {
			out.Asks = append(out.Asks, name)
		}
	}
	switch {
	case len(out.Fills) == 0:
		out.Fit = PageFitOther
	case len(out.Asks) > 0:
		out.Fit = PageFitNeeds
	default:
		out.Fit = PageFitReady
	}
	return out, true
}

func pageValueFor(name, inputType string, values []PageValue) (PageValue, bool) {
	byType := inputType == "task" || inputType == "repository"
	for _, value := range values {
		if byType && value.Type == inputType {
			return value, true
		}
		typeFits := value.Type == inputType || (inputType == "string" && value.Type == "integer")
		if !byType && value.Name == name && typeFits {
			return value, true
		}
	}
	return PageValue{}, false
}
