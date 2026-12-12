package service

import "context"

// ReviewGroupAll is the name of one-reviewer's one group.
const ReviewGroupAll = "all"

// oneReviewerPartition is legato-v1's Partition, one-reviewer: one group,
// every layer, every file.
type oneReviewerPartition struct{}

func (oneReviewerPartition) Partition(_ context.Context, in ReviewPartitionInput) (ReviewPartition, error) {
	prs := make([]int, 0, len(in.Layers))
	for _, pr := range in.Layers {
		prs = append(prs, pr.Number)
	}
	return ReviewPartition{Groups: []ReviewGroup{{Name: ReviewGroupAll, PRs: prs}}}, nil
}
