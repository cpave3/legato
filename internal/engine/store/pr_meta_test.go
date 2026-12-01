package store

import (
	"context"
	"testing"
)

func TestUpdatePRMeta(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "task1")

	prMeta := `{"branch":"feature/auth","pr_number":42}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	if got.PRMeta == nil || *got.PRMeta != prMeta {
		t.Errorf("PRMeta = %v, want %q", got.PRMeta, prMeta)
	}
}

func TestUpdatePRMetaClear(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "task1")

	// Set then clear
	prMeta := `{"branch":"feature/auth"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePRMeta(ctx, "task1", nil); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	if got.PRMeta != nil {
		t.Errorf("PRMeta = %v, want nil", got.PRMeta)
	}
}

func TestUpdatePRMetaNotFound(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()

	prMeta := `{"branch":"feature/auth"}`
	err := s.UpdatePRMeta(ctx, "nonexistent", &prMeta)
	if err != ErrNotFound {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestPRMetaSerializationRoundTrip(t *testing.T) {
	t.Parallel()
	original := &PRMeta{
		Branch:         "feature/auth",
		PRNumber:       42,
		PRURL:          "https://github.com/owner/repo/pull/42",
		State:          "OPEN",
		IsDraft:        false,
		CommentCount:   3,
		UpdatedAt:      "2026-03-20T10:00:00Z",
	}

	raw, err := MarshalPRMeta(original)
	if err != nil {
		t.Fatal(err)
	}

	parsed, err := ParsePRMeta(raw)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Branch != original.Branch {
		t.Errorf("Branch = %q, want %q", parsed.Branch, original.Branch)
	}
	if parsed.PRNumber != original.PRNumber {
		t.Errorf("PRNumber = %d, want %d", parsed.PRNumber, original.PRNumber)
	}
}

func TestParsePRMetaNil(t *testing.T) {
	t.Parallel()
	got, err := ParsePRMeta(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("got %v, want nil", got)
	}
}

func TestMarshalPRMetaNil(t *testing.T) {
	t.Parallel()
	got, err := MarshalPRMeta(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("got %v, want nil", got)
	}
}
