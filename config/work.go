package config

import (
	"errors"
	"strconv"
	"strings"
)

// WorkConfig is how work items (Mission Control) are judged.
type WorkConfig struct {
	// StallMultiplier multiplies every threshold after which work that makes
	// no progress is stalled; "" is 1.
	StallMultiplier string `yaml:"stall_multiplier"`
}

// The least and the most work.stall_multiplier may be.
const (
	minStallMultiplier = 0.1
	maxStallMultiplier = 100
)

var errStallMultiplier = errors.New("must be a number from 0.1 to 100, such as 1.5")

// Multiplier is work.stall_multiplier, 1 when it is unset.
func (w WorkConfig) Multiplier() float64 {
	if m, err := stallMultiplier(w.StallMultiplier); err == nil {
		return m
	}
	return 1
}

func stallMultiplier(text string) (float64, error) {
	if text = strings.TrimSpace(text); text == "" {
		return 1, nil
	}
	m, err := strconv.ParseFloat(text, 64)
	if err != nil || !(m >= minStallMultiplier && m <= maxStallMultiplier) {
		return 0, errStallMultiplier
	}
	return m, nil
}

func checkStallMultiplier(v any) error {
	_, err := stallMultiplier(v.(string))
	return err
}
