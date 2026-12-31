#!/bin/sh
set -e
if command -v mise >/dev/null 2>&1; then
  exec mise exec -- "$@"
fi
if [ -x "$HOME/.local/bin/mise" ]; then
  exec "$HOME/.local/bin/mise" exec -- "$@"
fi
echo "mise is required: curl -fsSL https://mise.run | sh" >&2
exit 1
