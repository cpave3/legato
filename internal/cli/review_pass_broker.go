package cli

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// ReviewPassAnswerResult is what `review_pass.answer` answers: the task the
// loop is kept on, the item and the answer recorded.
type ReviewPassAnswerResult struct {
	TaskID string `json:"task_id"`
	Item   string `json:"item"`
	Answer string `json:"answer"`
	// BlockedBy is what was declared with the answer (--blocked-by).
	BlockedBy *service.DeclaredCondition `json:"blocked_by,omitempty"`
}

// BlockedCheckAnswerer answers that a failing check waits for another pull
// request (service.WorkEngine).
type BlockedCheckAnswerer interface {
	AnswerBlockedCheck(ctx context.Context, who service.ReviewAnswerer, id, note, on string) (loopTask string, declared *service.DeclaredCondition, err error)
}

// ReviewPassBrokerOps are `legato review-pass feedback` and `answer` for the
// caller's session: the loop is the one the session's task authors, found
// from the session the broker token names and never from a task the agent
// names (B4). Only the author task's main slot is let through. hasSkill says
// whether the author's agent has a skill (the stack guidance names one); nil
// for none.
func ReviewPassBrokerOps(db *store.Store, hasSkill func(string) bool, answers BlockedCheckAnswerer) map[string]BrokerOp {
	answerer := func(caller BrokerCaller) service.ReviewAnswerer {
		return service.ReviewAnswerer{TaskID: caller.TaskID, ExecutionID: caller.ExecutionID}
	}
	return map[string]BrokerOp{
		"review_pass.feedback": func(ctx context.Context, caller BrokerCaller, _ json.RawMessage) (any, error) {
			view, err := service.OwnReviewFeedback(ctx, db, answerer(caller), service.ReviewFeedbackOptions{HasSkill: hasSkill})
			if err != nil {
				return nil, reviewPassRefusal(err)
			}
			return view, nil
		},
		"review_pass.answer": func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			var args struct {
				Item   string `json:"item"`
				Answer string `json:"answer"`
				Note   string `json:"note"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || args.Item == "" || args.Answer == "" {
				return nil, refuse("bad_request", "an item and its answer are required")
			}
			loopTask, err := service.AnswerOwnReviewItem(ctx, db, answerer(caller), args.Item, args.Answer, args.Note, time.Now())
			if err != nil {
				return nil, reviewPassRefusal(err)
			}
			return ReviewPassAnswerResult{TaskID: loopTask, Item: args.Item, Answer: args.Answer}, nil
		},
		"review_pass.answer_blocked": func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			var args struct {
				Item      string `json:"item"`
				Note      string `json:"note"`
				BlockedBy string `json:"blocked_by"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || args.Item == "" {
				return nil, refuse("bad_request", "an item and its answer are required")
			}
			result, err := AnswerBlockedCheck(ctx, answers, answerer(caller), args.Item, args.Note, args.BlockedBy)
			if err != nil {
				return nil, reviewPassRefusal(err)
			}
			return result, nil
		},
	}
}

// AnswerBlockedCheck is `legato review-pass answer --replied --blocked-by`.
func AnswerBlockedCheck(ctx context.Context, answers BlockedCheckAnswerer, who service.ReviewAnswerer, id, note, on string) (ReviewPassAnswerResult, error) {
	loopTask, declared, err := answers.AnswerBlockedCheck(ctx, who, id, note, on)
	return ReviewPassAnswerResult{TaskID: loopTask, Item: id, Answer: service.AnswerReplied, BlockedBy: declared}, err
}

// reviewPassRefusal is a review-pass error as the broker reports it: a
// caller who may not act is forbidden, a refused condition has its own code,
// anything else is rejected.
func reviewPassRefusal(err error) error {
	if errors.Is(err, service.ErrReviewAnswerRefused) {
		return refuse("forbidden", err.Error())
	}
	if code := ConditionErrorCode(err); code != "" {
		return refuse(code, err.Error())
	}
	return refuse("rejected", err.Error())
}
