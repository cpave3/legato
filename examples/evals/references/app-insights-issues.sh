#!/bin/sh
# The App Insights exceptions over the run's window, grouped by type and
# operation, as JSON: the recall judge's reference. Legato runs it in this
# folder when the run starts, with LEGATO_RUN_STARTED_AT set (RFC 3339, UTC),
# and keeps what it prints. Set APP_INSIGHTS_APP to your App Insights app ID.
# It reads through the Azure CLI's own sign-in, outside any agent.
set -eu
: "${APP_INSIGHTS_APP:?set APP_INSIGHTS_APP to the App Insights app ID}"
az monitor app-insights query --app "$APP_INSIGHTS_APP" --offset 24h --analytics-query "
exceptions
| where timestamp < datetime('${LEGATO_RUN_STARTED_AT}')
| summarize count = count() by type, operation_Name
| where count >= 3
| order by count desc" --output json
