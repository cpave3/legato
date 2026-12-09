#!/bin/sh
# stdin is {"tool", "args", "context", ...}: say what was asked, then count.
label=$(cat | sed -n 's/.*"label":"\([^"]*\)".*/\1/p')
echo "${label:-files}: $(ls | wc -l)"
