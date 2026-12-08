package server

import "testing"

// The agents list, full and compact, says where each agent was started and
// the job clone it works in (LEG-220).
func TestTheAgentsSayWhereTheyWereStarted(t *testing.T) {
	t.Parallel()
	srv := agentsServer()
	list := srv.agents.(*manyAgents).list
	list[0].WorkingDir = "/home/me/jobs/ex-1/widget"
	list[0].CloneID = 7
	list[0].CloneRepo = "acme/widget"
	list[0].CloneBranch = "legato/t-1"

	full := getAgents(t, srv, "?task=T-1,T-2")
	if full[0]["working_dir"] != "/home/me/jobs/ex-1/widget" {
		t.Fatalf("working_dir = %v", full[0]["working_dir"])
	}
	clone, _ := full[0]["clone"].(map[string]any)
	if clone["id"] != float64(7) || clone["repo"] != "acme/widget" || clone["branch"] != "legato/t-1" {
		t.Fatalf("clone = %v", full[0]["clone"])
	}
	if _, ok := full[1]["clone"]; ok {
		t.Fatalf("an agent in no clone has one: %v", full[1])
	}
	if _, ok := full[1]["working_dir"]; ok {
		t.Fatalf("an agent with no recorded directory has one: %v", full[1])
	}

	compact := getAgents(t, srv, "?view=compact&task=T-1")
	if compact[0]["working_dir"] != "/home/me/jobs/ex-1/widget" {
		t.Fatalf("compact working_dir = %v", compact[0]["working_dir"])
	}
}

// A held Stop's gate shows on the agent, full and compact, beside its
// working activity (LEG-700); none held, no field.
func TestTheAgentsSayWhatAHeldStopWaitsOn(t *testing.T) {
	t.Parallel()
	srv := agentsServer()
	list := srv.agents.(*manyAgents).list
	list[0].Activity = "working"
	list[0].HookGate = "checking codeeval"

	full := getAgents(t, srv, "?task=T-1,T-2")
	if full[0]["hook_gate"] != "checking codeeval" || full[0]["activity"] != "working" {
		t.Fatalf("agent = %v", full[0])
	}
	if _, ok := full[1]["hook_gate"]; ok {
		t.Fatalf("an agent with no held stop has a gate: %v", full[1])
	}
	if compact := getAgents(t, srv, "?view=compact&task=T-1"); compact[0]["hook_gate"] != "checking codeeval" {
		t.Fatalf("compact = %v", compact[0])
	}
}

// An eval's agent is marked eval, full and compact, so lists tag it
// (LEG-923); any other agent has no field.
func TestTheAgentsSayWhichAreAnEvals(t *testing.T) {
	t.Parallel()
	srv := agentsServer()
	srv.agents.(*manyAgents).list[0].Eval = true

	full := getAgents(t, srv, "?task=T-1,T-2")
	if full[0]["eval"] != true {
		t.Fatalf("agent = %v", full[0])
	}
	if _, ok := full[1]["eval"]; ok {
		t.Fatalf("an agent of no eval is marked: %v", full[1])
	}
	if compact := getAgents(t, srv, "?view=compact&task=T-1"); compact[0]["eval"] != true {
		t.Fatalf("compact = %v", compact[0])
	}
}
