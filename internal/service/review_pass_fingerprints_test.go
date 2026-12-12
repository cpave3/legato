package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/reviewscope"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// fingerprintRepo is a checkout with a main and a branch off it: one file
// edited and one added.
type fingerprintRepo struct {
	dir              string
	base, main, head string
}

func newFingerprintRepo(t *testing.T) fingerprintRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	home := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=a", "-c", "user.email=a@b"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("a.go", "package a\n")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	r := fingerprintRepo{dir: dir, base: git("rev-parse", "HEAD")}
	git("checkout", "-q", "-b", "work")
	write("a.go", "package a\n\nvar A = 1\n")
	write("b.go", "package a\n")
	git("add", ".")
	git("commit", "-q", "-m", "work")
	r.head = git("rev-parse", "HEAD")
	git("checkout", "-q", "main")
	write("c.go", "package a\n")
	git("add", ".")
	git("commit", "-q", "-m", "main moves")
	r.main = git("rev-parse", "HEAD")
	return r
}

func TestTheCheckoutReadsAPullRequestsBaseSHA(t *testing.T) {
	t.Parallel()
	r := newFingerprintRepo(t)
	ctx := context.Background()
	c := GitReviewCheckout{}
	for _, tc := range []struct {
		name, base, branch string
	}{
		{"GitHub's tip of the base", r.main, "nowhere"},
		{"the local branch when GitHub's tip is not here", strings.Repeat("a", 40), "main"},
		{"the branch when GitHub's word is not a commit ID", "--all", "main"},
	} {
		got, err := c.MergeBase(ctx, r.dir, tc.base, tc.branch, r.head)
		if err != nil || got != r.base {
			t.Errorf("%s: %q, %v; want %s", tc.name, got, err, r.base)
		}
	}
	if _, err := c.MergeBase(ctx, r.dir, "", "nowhere", r.head); err == nil {
		t.Error("no error for a base the checkout does not have")
	}
}

func TestTheCheckoutFingerprintsAPullRequestsFiles(t *testing.T) {
	t.Parallel()
	r := newFingerprintRepo(t)
	got, err := GitReviewCheckout{}.Fingerprints(context.Background(), r.dir, r.base, r.head)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Path != "a.go" || got[0].Status != "M" || got[1].Path != "b.go" || got[1].Status != "A" {
		t.Fatalf("got %+v", got)
	}
}

// fakeFingerprinter is a checkout that fingerprints by a table.
type fakeFingerprinter struct {
	ReviewCheckout
	files map[string][]reviewscope.FileFingerprint // head -> files
}

func (f fakeFingerprinter) MergeBase(_ context.Context, _, _, _, head string) (string, error) {
	return "base-" + head, nil
}

func (f fakeFingerprinter) Fingerprints(_ context.Context, _, _, head string) ([]reviewscope.FileFingerprint, error) {
	files, ok := f.files[head]
	if !ok {
		return nil, errors.New("unreadable")
	}
	return files, nil
}

func fingerprintPass(t *testing.T, checkout ReviewCheckout) (*ReviewPassService, *store.Store) {
	t.Helper()
	db := storetest.New(t)
	ctx := context.Background()
	createTask(t, db, "card-1")
	if err := db.SaveHandoffReview(ctx, store.HandoffReview{TaskID: "card-1", Phase: ReviewPhaseReviewing, Pass: 1}); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertHandoffReviewPass(ctx, store.HandoffReviewPass{TaskID: "card-1", Pass: 1, State: ReviewPassReviewing}, nil); err != nil {
		t.Fatal(err)
	}
	return NewReviewPassService(db, ReviewPassOptions{Checkout: checkout}), db
}

// A pull request that could not be fingerprinted is left out; the others
// are recorded, and the pass goes on.
func TestAPassRecordsEachPullRequestsFingerprints(t *testing.T) {
	t.Parallel()
	checkout := fakeFingerprinter{files: map[string][]reviewscope.FileFingerprint{
		"h7": {{Path: "a.go", Status: "M", PatchID: "p1"}, {Path: "new.go", OldPath: "old.go", Status: "R", PatchID: "p2"}},
	}}
	svc, db := fingerprintPass(t, checkout)
	ctx := context.Background()
	l := ReviewLoop{TaskID: "card-1"}
	pr7 := ReviewGitHubPR{Number: 7, Base: "main", HeadSHA: "h7"}
	pinned := []store.HandoffReviewPR{
		{Number: 7, HeadSHA: "h7", BaseSHA: svc.pinBase(ctx, l, "/dir", pr7)},
		{Number: 8, HeadSHA: "h8", BaseSHA: "base-h8"}, // unreadable
		{Number: 9, HeadSHA: "h9"},                     // no base SHA
	}
	svc.recordFingerprints(ctx, l, "/dir", 1, pinned)

	got, err := db.ReviewPassFingerprints(ctx, "card-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []store.ReviewPassFingerprint{
		{PR: 7, BaseSHA: "base-h7", HeadSHA: "h7", Path: "a.go", Status: "M", PatchID: "p1"},
		{PR: 7, BaseSHA: "base-h7", HeadSHA: "h7", Path: "new.go", OldPath: "old.go", Status: "R", PatchID: "p2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A checkout that does not fingerprint pins no base SHA and records none.
func TestACheckoutThatDoesNotFingerprintRecordsNone(t *testing.T) {
	t.Parallel()
	svc, db := fingerprintPass(t, plainCheckout{})
	ctx := context.Background()
	l := ReviewLoop{TaskID: "card-1"}
	if base := svc.pinBase(ctx, l, "/dir", ReviewGitHubPR{Number: 7, HeadSHA: "h7"}); base != "" {
		t.Fatalf("base SHA %q", base)
	}
	svc.recordFingerprints(ctx, l, "/dir", 1, []store.HandoffReviewPR{{Number: 7, HeadSHA: "h7", BaseSHA: "b"}})
	if got, err := db.ReviewPassFingerprints(ctx, "card-1", 1); err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want none", got, err)
	}
}

// plainCheckout is a checkout with only
// ReviewCheckout's methods.
type plainCheckout struct{ ReviewCheckout }
