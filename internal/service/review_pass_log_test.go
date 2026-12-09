package service

import (
	"bytes"
	"errors"
	"log"
	"os"
	"strings"
	"testing"
)

// LEG-1040: a loop whose step fails the same way on every tick logs it
// once, again only when the error changes or after the loop moved on.
// Not parallel: it swaps the standard logger.
func TestALoopsStepErrorIsLoggedOnceUntilItChanges(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	s := NewReviewPassService(nil, ReviewPassOptions{})
	stuck := errors.New("pass 2 is in flight")
	for range 3 {
		s.logStep("card", stuck)
	}
	s.logStep("other", stuck)
	s.logStep("card", errors.New("another"))
	s.logStep("card", nil)
	s.logStep("card", stuck)
	if lines := strings.Count(out.String(), "\n"); lines != 4 {
		t.Fatalf("%d lines:\n%s", lines, out.String())
	}
}
