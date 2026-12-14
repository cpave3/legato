// Package reviewscope holds pure helpers that decide how a review pass
// treats the files a change touches, knowing nothing of Legato:
//
//   - Classify matches repository paths against glob Rules
//     (doublestar syntax), each match with its reason, and SkimRules is
//     Legato's own built-in list of files a reviewer may skim (lockfiles,
//     generated, vendored and built files);
//   - ParseGitattributes and ReadGitattributes read .gitattributes files
//     and say which paths they mark linguist-generated or -diff;
//   - GroupByDirectory groups paths by their first-level directory, in
//     sorted order, each group cut into batches of at most N;
//   - Fingerprints gives each file a base-to-head diff changes a patch ID
//     (git patch-id --stable of its patch, with its status, modes and
//     paths), which a rebase that leaves the patch as it was keeps;
//   - Lines, Overlap and IoU compare the line ranges of findings (lines
//     shared, and intersection over union), as the finding_overlap eval
//     check matches a review's findings to seeded ones.
//
// It runs no git of its own and reads only what it is given (bytes or an
// fs.FS); Fingerprints runs git through the Git runner its caller gives.
// Nothing here reads a clock or randomness: the same input always gives the
// same output. Paths are repository-relative with forward slashes.
package reviewscope
