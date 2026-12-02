# Third-party notice: the Elephant-Goldfish Model

The spec template (`template-egm.md`) and the critic lenses `comprehension`,
`zoom_out`, `style` and `readiness` (`lens-*.md`) used by Legato's built-in
`refine` workflow are adapted from the Elephant-Goldfish Model by Google,
<https://github.com/google/elephant-goldfish-model>, read at commit
`a05c9c7`, licensed under the Apache License, Version 2.0 (`LICENSE-egm`
in this folder).

What was adapted, and from where:

- `template-egm.md`: `skills/egm-draft/references/design_doc.md`. Sections
  renamed and reordered (Overview of at most five sentences first; Open
  questions name who answers and what is assumed meanwhile; Decisions with
  their rejected alternatives in place of Alternatives Considered; Risks in
  place of Non-Functional Requirements; the Implementation section in
  slices with Verification commands), and the provenance line dropped.
- `lens-comprehension.md`: `agents/comprehension.md` (review mode only; the
  paraphrase is written to a file of its own).
- `lens-zoom-out.md`: `agents/zoom_out.md` and
  `resources/document_standards/zoom-out-standard.md` (review mode only;
  code search only when the critic is given the repository).
- `lens-style.md`: `agents/style.md` (review mode only).
- `lens-readiness.md`: `agents/implementation_readiness.md` and
  `resources/document_standards/implementation-readiness-standard.md`
  (review mode only; it judges the Implementation section).
- The author's rules for contesting and declining findings (in
  `internal/service/workflow_refine_answer.go`): `skills/egm-resolve/SKILL.md`.

Every lens writes Legato's findings file instead of EGM's report, and grades
findings blocking or minor instead of Blocker, Major and Nit.
