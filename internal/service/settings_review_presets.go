package service

import (
	"context"
	"fmt"

	"github.com/cpave3/legato/config"
)

// Settings refuse an edit that would leave review_passes.preset naming a
// review preset that is not there or cannot be used (LEG-1073), so such a
// value is refused when it is saved, with the reason, rather than taken
// live and logged at every later start.

// editsReviewPresets says whether an edit of key can change what
// review_passes.preset resolves to.
func editsReviewPresets(key string) bool {
	return key == "review_passes.preset" || key == reviewPresetList
}

// checkEditedReviewPresets refuses cfg, the effective configuration after
// an edit of key, when its default review preset does not resolve, or when
// entry (a review_passes.presets entry just set) cannot be used, as the
// catalog's Save does.
func checkEditedReviewPresets(cfg *config.Config, key, entry string) error {
	if !editsReviewPresets(key) {
		return nil
	}
	reg := BuiltinReviewModules()
	if entry != "" {
		if e, ok := findReviewPreset(ReviewPresetsOf(cfg, reg), entry); ok && !e.Valid {
			return fmt.Errorf("%s %q: %w", reviewPresetList, e.Name, &reviewPresetInvalidError{reason: e.Reason})
		}
	}
	return CheckDefaultReviewPreset(cfg, reg)
}

// checkReviewPresetRemoval refuses removing (or renaming to rename) a
// saved review preset that the default review preset names or extends.
func (s *SettingsService) checkReviewPresetRemoval(ctx context.Context, list, name, rename string) error {
	if list != reviewPresetList {
		return nil
	}
	cfg, err := s.effectiveWithoutEntry(ctx, list, name, rename)
	if err != nil {
		return err
	}
	return checkEditedReviewPresets(cfg, list, "")
}
