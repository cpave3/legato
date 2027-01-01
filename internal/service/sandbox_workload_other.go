//go:build !linux

package service

import (
	"errors"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/sandbox"
)

func addWorkload(*sandbox.Plan, SandboxPlanInput, config.SandboxWorkload) error {
	return errors.New("repository workloads require Linux")
}
