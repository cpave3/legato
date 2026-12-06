package obsidianvault

import "errors"

// updateAttempts is how many times Update reads, changes and writes a page
// before it gives up on one that keeps changing.
const updateAttempts = 3

// Update changes a page in place, for appends: it reads the page, calls fn
// with its bytes, and writes the result as Replace does, based on the
// version it read. If the page changed in between it tries again, calling
// fn on the new bytes, 3 attempts in all; then it returns *ConflictError,
// or ErrUnstable when the page was still changing as the last attempt read it.
// An error from fn is returned as is and nothing is written. A missing
// page is ErrNotFound, and nothing is created. before is the version fn's
// change was made on top of.
func (v *Vault) Update(path string, fn func(current []byte) ([]byte, error)) (before string, w Written, err error) {
	segs, err := pagePath(path)
	if err != nil {
		return "", Written{}, err
	}
	root, err := v.open(true)
	if err != nil {
		return "", Written{}, err
	}
	defer root.Close()
	real, err := resolve(root, segs)
	if err != nil {
		return "", Written{}, err
	}
	for range updateAttempts {
		var page Page
		page, err = v.readPage(root, real)
		if errors.Is(err, ErrUnstable) {
			continue
		}
		if err != nil {
			return "", Written{}, err
		}
		next, fnErr := fn(page.Bytes)
		if fnErr != nil {
			return "", Written{}, fnErr
		}
		if err = v.checkSize(int64(len(next))); err != nil {
			return "", Written{}, err
		}
		w, err = v.replace(root, real, next, page.Version)
		var conflict *ConflictError
		if errors.As(err, &conflict) || errors.Is(err, ErrUnstable) {
			continue
		}
		if err != nil {
			return "", Written{}, err
		}
		return page.Version, w, nil
	}
	return "", Written{}, err
}
