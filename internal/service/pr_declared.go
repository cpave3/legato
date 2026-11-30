package service

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/cpave3/legato/internal/engine/github"
)

// Pull requests that a declared condition alone waits for (LEG-740): no card
// tracks them and no loop has them, so nothing says they exist. Each is read
// by itself, as GitHub answers a read of several with an error when one is
// not there, and ever more rarely while that fails.

// declaredPRRetries is how long until a read that failed is tried again, the
// last for good; declaredPRsPerRead how many are read at a time.
var declaredPRRetries = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

const declaredPRsPerRead = 10

// prRetry is how often the read of a pull request failed, and when it is due
// again.
type prRetry struct {
	failed int
	due    time.Time
}

// readDeclaredTargets reads those that are due, apart from all others.
func (p *prTrackingService) readDeclaredTargets(ctx context.Context, now time.Time) {
	targets, err := p.store.DeclaredPRTargets(ctx, now, p.resolvedInterval)
	if err != nil {
		log.Printf("PR tracking: the pull requests conditions wait for: %v", err)
		return
	}
	retries := map[string]prRetry{}
	read := 0
	for _, target := range targets {
		retry := p.declaredRetries[target]
		if read < declaredPRsPerRead && !now.Before(retry.due) {
			read++
			retry = p.readDeclared(ctx, target, retry.failed, now)
		}
		retries[target] = retry
	}
	p.declaredRetries = retries
}

// readDeclared reads one, whose reads failed so often, and says when it is
// due again.
func (p *prTrackingService) readDeclared(ctx context.Context, target string, failed int, now time.Time) prRetry {
	repo, number, ok := parseWorkPRID(target)
	if !ok {
		return prRetry{failed: failed + 1, due: now.Add(declaredPRRetries[len(declaredPRRetries)-1])}
	}
	if err := p.readStatuses(ctx, repo, []int{number}); err != nil {
		log.Printf("PR tracking: reading %s, which a condition waits for: %v", target, err)
		return prRetry{failed: failed + 1, due: now.Add(declaredPRRetries[min(failed, len(declaredPRRetries)-1)])}
	}
	return prRetry{}
}

// prNotFound says a read failed because GitHub has no such pull request, or
// has none that Legato may read.
func prNotFound(err error) bool {
	var refused *github.APIError
	return errors.As(err, &refused) && refused.Kind == github.ErrorNotFound
}

// The instance values that keep the operator's GitHub login, and which token
// it is of.
const (
	operatorLoginKey = "github.operator_login"
	operatorTokenKey = "github.operator_token"
)

// operatorLoginEvery is how long the operator's login is good for, and
// operatorLoginRetry how long until GitHub is asked again when it did not
// say.
const (
	operatorLoginEvery = 24 * time.Hour
	operatorLoginRetry = time.Hour
)

// operatorToken is a GitHub client that says whose token it has.
type operatorToken interface {
	// TokenMark tells one token from another, and tells nothing of it.
	TokenMark() string
	Login() (string, error)
}

// learnOperator keeps the operator's GitHub login, whose token Legato reads
// GitHub with: what a review someone else owes is told from (LEG-740).
// Another token's login is forgotten at once.
func (p *prTrackingService) learnOperator(ctx context.Context, now time.Time) {
	gh, ok := p.gh.(operatorToken)
	if !ok || now.Before(p.operatorDue) {
		return
	}
	p.operatorDue = now.Add(operatorLoginRetry)
	if err := p.askOperator(ctx, gh); err != nil {
		log.Printf("PR tracking: whose GitHub token this is: %v", err)
		return
	}
	p.operatorDue = now.Add(operatorLoginEvery)
}

func (p *prTrackingService) askOperator(ctx context.Context, gh operatorToken) error {
	mark := gh.TokenMark()
	kept, err := p.store.GetInstanceValue(ctx, operatorTokenKey)
	if err != nil {
		return err
	}
	if kept != mark {
		if err := p.store.SetInstanceValue(ctx, operatorLoginKey, ""); err != nil {
			return err
		}
		if err := p.store.SetInstanceValue(ctx, operatorTokenKey, mark); err != nil {
			return err
		}
	}
	login, err := gh.Login()
	if err == nil && login == "" {
		err = errors.New("GitHub does not say")
	}
	if err != nil {
		return err
	}
	return p.store.SetInstanceValue(ctx, operatorLoginKey, login)
}
