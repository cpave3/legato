package gitrepo

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// MissingRefError is a ref FetchRefs was asked for that the cache has
// not got: no branch, tag, ref or commit of that name.
type MissingRefError struct {
	Ref string
}

func (e *MissingRefError) Error() string {
	return fmt.Sprintf("%s is no branch, tag, ref or commit of the repository's cache", e.Ref)
}

// FetchRefs gives a job clone the refs an eval fixture names, from the
// cache it borrows its objects from, and returns the commit each is at.
// A ref is a branch (fetched as origin's, refs/remotes/origin/<branch>),
// a tag, a full ref such as refs/pull/7/head (fetched under its own
// name), or a commit, which the clone already reaches through the cache's
// objects. The first ref the cache lacks is a *MissingRefError; nothing
// is fetched for the refs after it.
func (r Runner) FetchRefs(ctx context.Context, clone, cache string, refs []string) (map[string]string, error) {
	cache, err := filepath.Abs(cache)
	if err != nil {
		return nil, err
	}
	commits := make(map[string]string, len(refs))
	for _, ref := range refs {
		if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, ": \t\n^~") {
			return nil, fmt.Errorf("%q is not a ref to fetch", ref)
		}
		source, dest, err := r.placeRef(ctx, cache, ref)
		if err != nil {
			return nil, err
		}
		if source != "" {
			if _, err := r.run(ctx, clone, nil, "fetch", "--quiet", "--no-tags", "file://"+cache, "+"+source+":"+dest); err != nil {
				return nil, fmt.Errorf("fetch %s from the cache: %w", ref, err)
			}
		}
		commit, err := r.run(ctx, clone, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", dest+"^{commit}")
		if err != nil {
			return nil, &MissingRefError{Ref: ref}
		}
		commits[ref] = commit
	}
	return commits, nil
}

// placeRef finds ref in the cache: the full ref to fetch and where the
// clone keeps it, or for a commit no ref to fetch and the commit itself.
func (r Runner) placeRef(ctx context.Context, cache, ref string) (source, dest string, err error) {
	resolve := func(name string) (string, bool) {
		commit, err := r.run(ctx, "", nil, "--git-dir", cache, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
		return commit, err == nil
	}
	has := func(full string) bool {
		_, ok := resolve(full)
		return ok
	}
	switch {
	case strings.HasPrefix(ref, "refs/"):
		if has(ref) {
			return ref, ref, nil
		}
	case has("refs/heads/" + ref):
		return "refs/heads/" + ref, "refs/remotes/origin/" + ref, nil
	case has("refs/tags/" + ref):
		return "refs/tags/" + ref, "refs/tags/" + ref, nil
	case commitID.MatchString(ref):
		if commit, ok := resolve(ref); ok {
			return "", commit, nil
		}
	}
	return "", "", &MissingRefError{Ref: ref}
}
