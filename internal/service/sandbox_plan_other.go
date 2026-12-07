//go:build !darwin

package service

// Other systems have no places of their own beyond sandbox_plan.go's.
var platformToolchainsRW, platformForbidden []string
