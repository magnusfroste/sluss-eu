#!/bin/sh
# Picks which Sluss program the image runs. Both are in the image:
#
#   router      full Sluss: the console, sign-in, policy packs, audit chain
#   sluss-lite  the same API and routing core with four plain pages, for a
#               host of agents (see docs/07-operations/sluss-lite.md)
#
# Choose with SLUSS_EDITION=full|lite, or with the first argument:
#   docker run IMAGE lite      docker run IMAGE full
# The default is full, so an existing deployment keeps running the router.
set -e

edition="${SLUSS_EDITION:-full}"
case "$1" in
  lite|full) edition="$1"; shift ;;
esac

case "$edition" in
  lite) exec sluss-lite "$@" ;;
  full) exec router "$@" ;;
  *) echo "SLUSS_EDITION must be full or lite, not: $edition" >&2; exit 64 ;;
esac
