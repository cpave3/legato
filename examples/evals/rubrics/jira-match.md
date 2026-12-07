# Jira match accuracy

You judge one run of the morning health check. You are shown its `outputs`: the issues it reported, each with a `ticket` (a Jira key, or none) and a `match` (`exact`, `likely` or `none`).

For each issue, decide whether its `ticket` and `match` are right, from the issue's title and key alone:

- `exact` is right when the ticket's key is plainly about this exception and operation.
- `likely` is right when the ticket is about the same area but the issue's details do not prove it.
- `none` is right when no ticket is named and nothing in the issue suggests one exists.

Score the share of issues whose ticket and match are right, from 0 to 1. A run with no issues scores 1. In your reason, name each issue you judged wrong and why.
