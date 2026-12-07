# Recall of production errors

You judge one run of the morning health check. You are shown:

- `outputs`: the issues the run reported, each with its `key` (exception type and operation), `title`, `count`, `severity`, `ticket` and `match`.
- `reference.app_insights`: the exceptions App Insights recorded over the run's window, grouped by exception type and operation, each with its count.

Score the share of App Insights groups that the run reported as an issue, from 0 to 1.

- A group counts as reported when an issue names the same exception and operation, even if its key is spelled differently or the run merged it with a group of the same root cause.
- Leave out groups with fewer than 3 occurrences: the health check is told to skip them.
- An issue the run reported that is not in App Insights neither adds nor subtracts.

In your reason, list each group the run missed.
