package service

import (
	"context"
	"fmt"
	"time"
)

// KnowledgeHealthReport is the knowledge base's health with what the last
// scan of its root recorded (LEG-846). The scan fields are nil before the
// first scan: PageCount and Conflicted until a scan has completed,
// UnavailableSince and ScanError while the root can be read. Each comes
// from the database, so every Legato on the data folder reports the same.
type KnowledgeHealthReport struct {
	KnowledgeHealth
	LastScanAt       *time.Time
	PageCount        *int
	Conflicted       *int
	UnavailableSince *time.Time
	ScanError        *string
}

// HealthReport is Health with the scan record of its root. With no driver
// or no vault there is no root, and no scan is read.
func (s *KnowledgeService) HealthReport(ctx context.Context) (KnowledgeHealthReport, error) {
	report := KnowledgeHealthReport{KnowledgeHealth: s.Health(ctx)}
	if report.Root == "" {
		return report, nil
	}
	rec, err := s.db.KnowledgeScanByRoot(ctx, report.Root)
	if err != nil {
		return KnowledgeHealthReport{}, fmt.Errorf("read the scan of %s: %w", report.Root, err)
	}
	report.LastScanAt, report.UnavailableSince = rec.LastScanAt, rec.UnavailableSince
	if rec.LastScanAt != nil {
		report.PageCount, report.Conflicted = &rec.PageCount, &rec.Conflicted
	}
	if rec.Error != "" {
		report.ScanError = &rec.Error
	}
	return report, nil
}
