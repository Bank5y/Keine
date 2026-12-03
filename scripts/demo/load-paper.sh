#!/usr/bin/env bash
# load-paper.sh PAGE: a paper's LaTeXML page (saved from arxiv.org/html/<id>v<n>),
# cleaned by the working tree's cleaner, in the place of the demo's ReAct text
# (/papers/<ReAct's id>/read), to look at how it reads. Its images are missing.
# Waits for the demo (scripts/demo/run.sh) to have fetched ReAct, which would
# otherwise overwrite it. See docs/paper-rendering.md.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
PG=${DEMO_PG_NAME:-keine-demo-pg}
page=$(realpath "$1")
psql() { docker exec -i "$PG" psql -q -At -U postgres -d keine "$@"; }
for _ in $(seq 1 60); do
  [[ $(psql -c "SELECT t.state FROM paper_texts t JOIN papers p ON p.id = t.paper_id WHERE p.arxiv_id = '2210.03629' AND t.owner_id IS NULL") == ready ]] && break
  sleep 1
done
(cd "$ROOT" && go run ./scripts/demo/loadpaper "$page") | psql
echo "loaded: ${DEMO_URL:-http://127.0.0.1:18080}/papers/$(psql -c "SELECT id FROM papers WHERE arxiv_id = '2210.03629'")/read" 2>/dev/null || true
