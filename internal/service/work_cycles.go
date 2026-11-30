package service

import (
	"slices"
	"strings"
)

// Loops of conditions (LEG-740), found over what is waited for and not over
// items: two items may wait for each other at different points. A node is
// what a condition names (a pull request's merge, a card's closing, its
// running, its decision), what holds a whole item, or its landing. A merge
// needs what holds its whole item, and what holds it alone; a card's landing,
// which its closing and running need, needs each of its merges; a decision
// needs nothing.

// workNode names one of those.
type workNode struct{ kind, id string }

// workNeed is something a node needs; says is the condition that says so in
// words, "" for what follows from the node itself.
type workNeed struct {
	node workNode
	says string
}

type workGraph map[workNode][]workNeed

const (
	workNodeWhole = "whole"
	workNodeLand  = "land"
)

func (g workGraph) need(from, to workNode, says string) {
	if need := (workNeed{to, says}); !slices.Contains(g[from], need) {
		g[from] = append(g[from], need)
	}
}

// add takes in what an item waits for.
func (g workGraph) add(taskID, key string, conditions []WorkCondition) {
	land, whole := workNode{workNodeLand, taskID}, workNode{workNodeWhole, taskID}
	g.need(land, whole, "")
	for _, c := range conditions {
		from, to := whole, workNode{c.Predicate, c.Target}
		if c.On != "" {
			from = workNode{WorkPredicateMerged, c.On}
			g.need(land, from, "")
		}
		g.need(from, to, key+" waits for "+c.Label)
		g.addTarget(to, c.Of)
	}
}

// addTarget takes in what a target of an item needs by itself.
func (g workGraph) addTarget(target workNode, of *WorkConditionOf) {
	switch {
	case of == nil:
	case target.kind == WorkPredicateMerged:
		g.need(target, workNode{workNodeWhole, of.TaskID}, "")
	case target.kind == WorkPredicateClosed || target.kind == WorkPredicateRunning:
		g.need(target, workNode{workNodeLand, of.TaskID}, "")
	}
}

// addStack takes in how a card's own pull requests stand on each other.
func (g workGraph) addStack(open []*WorkPRFact) {
	for _, pr := range open {
		for _, base := range open {
			if pr.stackedOn(base) {
				g.need(workNode{WorkPredicateMerged, pr.id()}, workNode{WorkPredicateMerged, base.id()}, "")
			}
		}
	}
}

// cycle says the loop that what holds an item is in, or what holds a pull
// request of it, in words; "" for none.
func (g workGraph) cycle(taskID string) string {
	for _, held := range g[workNode{workNodeLand, taskID}] {
		if says := g.back(held.node, held.node, map[workNode]bool{}); len(says) > 0 {
			return strings.Join(says, ", ")
		}
	}
	return ""
}

// back is what is said on the way from a node to another, nil where there is
// no way.
func (g workGraph) back(from, to workNode, seen map[workNode]bool) []string {
	for _, need := range g[from] {
		says := []string{}
		if need.says != "" {
			says = append(says, need.says)
		}
		if need.node == to {
			return says
		}
		if seen[need.node] {
			continue
		}
		seen[need.node] = true
		if rest := g.back(need.node, to, seen); rest != nil {
			return append(says, rest...)
		}
	}
	return nil
}

// unmetOf are the conditions that are unmet.
func unmetOf(conditions []WorkCondition) []WorkCondition {
	return slices.DeleteFunc(slices.Clone(conditions), func(c WorkCondition) bool { return c.Answer != WorkUnmet })
}
